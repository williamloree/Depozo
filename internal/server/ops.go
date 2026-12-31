package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/williamloree/depozo/internal/backup"
	"github.com/williamloree/depozo/internal/ci"
	"github.com/williamloree/depozo/internal/s3"
	"github.com/williamloree/depozo/internal/store"
)

// These pages belong to the server, not to a project. No project can be named "-".
func (s *Server) serverRoutes() []route {
	return []route{
		{"GET /-/server", owner, false, s.serverPage},
		{"GET /-/server/space", owner, false, s.space},
		{"POST /-/server/tidy", owner, false, s.tidy},
		{"POST /-/server/alerts", owner, false, s.saveAlerts},
		{"POST /-/server/updates", owner, false, s.saveUpdates},
		{"GET /-/server/update", owner, false, s.updatePage},
		{"POST /-/server/update", owner, false, s.update},
		{"GET /-/backups", owner, false, s.backupsPage},
		{"GET /-/backups/file", owner, false, s.fullBackup},
		{"POST /-/backups/first", owner, false, s.firstBackup},
		{"POST /-/backups/storage", owner, false, s.saveStorage},
		{"POST /-/backups/now", owner, false, s.sendBackup},
	}
}

// housekeeping does what must happen at certain times, until ctx ends.
func (s *Server) housekeeping(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		now := time.Now()
		s.Deploys.Minute(ctx, now)
		go s.checkNews(ctx, now)
		if p := s.plan(); s.Deploys.Bucket() != nil && ci.Due(now, p.Hour, max(p.At, p.Since)) {
			go func() {
				if err := s.remoteBackup(ctx); err != nil {
					s.notify("The backup of Depozo failed: %s", err.Error())
				}
			}()
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// ---- the server

func (s *Server) serverPage(c *Ctx) error {
	var alerts alertSetting
	s.Deploys.Setting("alerts", &alerts)
	var news newsSetting
	s.Deploys.Setting("news", &news)
	failed, _ := os.ReadFile(filepath.Join(s.Data, ci.UpdateError))
	data := map[string]any{"Tab": "server", "Doc": "server", "Alerts": alerts.Address != "", "News": news, "New": s.news.Load(), "Failed": string(failed), "Os": runtime.GOOS + "/" + runtime.GOARCH}
	if err := s.Deploys.CanUpdate(c.Context()); err != nil {
		data["Manual"] = err.Error()
	}
	return s.ok(c, "server.html", "Server", data)
}

// space is loaded after the page: Docker may need several seconds to measure its folders.
func (s *Server) space(c *Ctx) error {
	ctx, stop := context.WithTimeout(c.Context(), 40*time.Second)
	defer stop()
	sp, err := s.Deploys.Space(ctx)
	if err != nil {
		return dockerErr(err)
	}
	return s.ok(c, "space.html", "Server", map[string]any{"Space": sp})
}

func (s *Server) tidy(c *Ctx) error {
	ctx, stop := context.WithTimeout(context.WithoutCancel(c.Context()), 5*time.Minute)
	defer stop()
	do := s.Deploys.Tidy
	if c.Form("do") == "cache" {
		do = s.Deploys.DropCache
	}
	if err := do(ctx); err != nil {
		return dockerErr(err)
	}
	return c.Go("/-/server#space")
}

// ---- alerts

type alertSetting struct{ Address, Lang string }

var hookClient = &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// notify writes to the address the owner chose, in the language they had then.
func (s *Server) notify(msg string, args ...any) {
	slog.Warn("alert", "text", fmt.Sprintf(msg, args...))
	var a alertSetting
	if !s.Deploys.Setting("alerts", &a) {
		return
	}
	go func() {
		if err := post(a, tr(a.Lang, msg, args...)); err != nil {
			slog.Error("alert", "err", err)
		}
	}()
}

// post sends a text that Discord, Slack and Mattermost all understand.
func post(a alertSetting, text string) error {
	if r := []rune(text); len(r) > 1500 {
		text = string(r[:1500]) + "…"
	}
	text = "Depozo: " + text
	slack := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(text) // a commit title must not call everyone
	b, _ := json.Marshal(map[string]any{"content": text, "text": slack, "allowed_mentions": map[string]any{"parse": []string{}}})
	res, err := hookClient.Post(a.Address, "application/json", bytes.NewReader(b))
	if err != nil {
		var u *url.Error
		if errors.As(err, &u) { // the address is a secret
			err = u.Err
		}
		return err
	}
	res.Body.Close()
	if res.StatusCode >= 300 {
		return errors.New(res.Status)
	}
	return nil
}

func (s *Server) saveAlerts(c *Ctx) error {
	a := alertSetting{c.Form("address"), c.Lang}
	if a.Address == "" {
		if err := s.Deploys.SetSetting("alerts", nil); err != nil {
			return err
		}
		return c.Go("/-/server#alerts")
	}
	if u, err := url.Parse(a.Address); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return fail(400, "The address must start with https://")
	}
	if err := post(a, tr(c.Lang, "Alerts will arrive here.")); err != nil {
		return fail(400, "This address did not accept the test message: %s", err.Error())
	}
	if err := s.Deploys.SetSetting("alerts", a); err != nil {
		return err
	}
	return c.Go("/-/server#alerts")
}

// ---- backups of Depozo itself, and where all copies go

// planSetting is when Depozo sends its own copy.
type planSetting struct {
	Hour, Keep int
	Since, At  int64 // the choice, the last try
	Error      string
}

func (s *Server) plan() planSetting {
	p := planSetting{Hour: 4, Keep: 7}
	s.Deploys.Setting("plan", &p)
	return p
}

func (s *Server) backupsPage(c *Ctx) error {
	list, err := s.services(c)
	if err != nil {
		return err
	}
	list = slices.DeleteFunc(list, func(v service) bool { return v.Pull != 0 })
	var g guideSetting
	s.Deploys.Setting("guide", &g)
	b, with := s.Deploys.Bucket(), c.R.URL.Query().Get("with")
	data := map[string]any{"Tab": "backups", "Doc": "backups", "Envs": list, "Plan": s.plan(), "Hours": dayHours, "Clock": time.Now().Format("15:04 MST"), "With": with, "Far": b != nil}
	if b == nil {
		b = &s3.Bucket{Region: "auto"}
	}
	data["B"] = b
	if !g.Done && (with == "save" || !data["Far"].(bool)) { // the first time, one question after the other
		return s.ok(c, "backups_first.html", "Backups", data)
	}
	return s.ok(c, "backups.html", "Backups", data)
}

// guideSetting remembers that the owner has set the backups up once.
type guideSetting struct{ Done bool }

// firstBackup ends the guide: the chosen services are saved now, then each day.
func (s *Server) firstBackup(c *Ctx) error {
	hour, keep, err := readPlan(c)
	if err != nil {
		return err
	}
	list, err := s.services(c)
	if err != nil {
		return err
	}
	var chosen []store.Env
	for _, v := range list {
		if v.Pull != 0 {
			continue
		}
		at := hour
		if c.Form(fmt.Sprintf("env%d", v.ID)) == "" {
			at = -1
		} else {
			chosen = append(chosen, v.Env)
		}
		if _, err := s.DB.Exec("UPDATE envs SET save_hour = ?, save_keep = ? WHERE id = ?", at, keep, v.ID); err != nil {
			return err
		}
	}
	if err := s.Deploys.SetSetting("guide", guideSetting{true}); err != nil {
		return err
	}
	far := s.Deploys.Bucket() != nil
	go func() { // may be long: the page shows what is done
		ctx := context.Background()
		for _, e := range chosen {
			if err := s.Deploys.Save(ctx, e, time.Minute); err != nil && !errors.Is(err, ci.ErrNothing) {
				slog.Error("first backup", "env", e.Name, "err", err)
			}
		}
		if far {
			if err := s.remoteBackup(ctx); err != nil {
				slog.Error("first backup", "err", err)
			}
		}
	}()
	return c.Go("/-/backups?started=1")
}

func (s *Server) saveStorage(c *Ctx) error {
	if c.Form("do") == "delete" {
		if err := s.Deploys.SetSetting("storage", nil); err != nil {
			return err
		}
		return c.Go("/-/backups")
	}
	b := s3.Bucket{Endpoint: strings.TrimRight(c.Form("endpoint"), "/"), Region: c.Form("region"), Name: c.Form("bucket"), Prefix: strings.Trim(c.Form("prefix"), "/"), Key: c.Form("key"), Secret: c.Form("secret")}
	if b.Prefix != "" {
		b.Prefix += "/"
	}
	if old := s.Deploys.Bucket(); old != nil && b.Secret == "" && old.Endpoint == b.Endpoint && old.Key == b.Key {
		b.Secret = old.Secret // never sent elsewhere than where it was given for
	}
	if !b.Valid() {
		return fail(400, "Fill in the address, the bucket, the key and its secret")
	}
	hour, keep, err := readPlan(c)
	if err != nil {
		return err
	}
	ctx, stop := context.WithTimeout(c.Context(), 20*time.Second)
	defer stop()
	const probe = "depozo-test.txt"
	err = b.Put(ctx, probe, strings.NewReader("ok"), 2)
	if err == nil {
		_, err = b.List(ctx, probe)
	}
	if err == nil {
		err = b.Delete(ctx, probe)
	}
	if err != nil {
		return fail(400, "This storage refused a test file: %s", err.Error())
	}
	p := s.plan()
	p.Hour, p.Keep, p.Since = hour, keep, store.Now()
	if err := errors.Join(s.Deploys.SetSetting("storage", b), s.Deploys.SetSetting("plan", p)); err != nil {
		return err
	}
	if c.Form("guide") != "" {
		return c.Go("/-/backups?with=save")
	}
	return c.Go("/-/backups")
}

// snapshot prepares the whole file first, so that a slow network never blocks pushes.
func (s *Server) snapshot(skip ...string) (*os.File, int64, error) {
	for i := 0; !s.gate.TryLock(); i++ {
		if i > 300 {
			return nil, 0, fail(503, "A push or an upload is still running, try again later")
		}
		time.Sleep(100 * time.Millisecond)
	}
	f, err := os.CreateTemp(s.Data, "backup-*.tmp")
	if err == nil {
		err = backup.Write(f, s.DB, s.Data, skip...)
	}
	s.gate.Unlock()
	var n int64
	if err == nil {
		n, err = f.Seek(0, io.SeekCurrent)
	}
	if err == nil {
		_, err = f.Seek(0, io.SeekStart)
	}
	if err != nil && f != nil {
		f.Close()
		os.Remove(f.Name())
	}
	return f, n, err
}

func (s *Server) fullBackup(c *Ctx) error {
	f, n, err := s.snapshot()
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	c.W.Header().Set("Content-Type", "application/gzip")
	c.W.Header().Set("Content-Length", strconv.FormatInt(n, 10))
	c.W.Header().Set("Content-Disposition", attachment("depozo-"+time.Now().Format("2006-01-02")+".tar.gz"))
	io.Copy(c.W, f)
	return nil
}

// remoteBackup sends Depozo itself. The copies of environments are already there, each on its own.
func (s *Server) remoteBackup(ctx context.Context) error {
	if !s.sending.TryLock() {
		return fail(409, "A backup is already running")
	}
	defer s.sending.Unlock()
	b, p := s.Deploys.Bucket(), s.plan()
	if b == nil {
		return fail(400, "Choose a storage first")
	}
	p.At = time.Now().Unix() // even when it fails: the next try is tomorrow
	if err := s.Deploys.SetSetting("plan", p); err != nil {
		return err
	}
	ctx, stop := context.WithTimeout(ctx, 2*time.Hour)
	defer stop()
	f, n, err := s.snapshot("dumps")
	if err == nil {
		defer os.Remove(f.Name())
		defer f.Close()
		const folder = "_depozo/" // no environment can have this name
		if err = b.Put(ctx, folder+time.Now().UTC().Format("2006-01-02_150405")+".tar.gz", f, n); err == nil {
			err = ci.Rotate(ctx, *b, folder, p.Keep)
		}
	}
	if p.Error = ""; err != nil {
		p.Error = err.Error()
	}
	return errors.Join(err, s.Deploys.SetSetting("plan", p))
}

func (s *Server) sendBackup(c *Ctx) error {
	if err := s.remoteBackup(context.WithoutCancel(c.Context())); err != nil {
		return dockerErr(err)
	}
	return c.Go("/-/backups")
}

// ---- new versions of Depozo

// Release is a version announced on GitHub.
type Release struct {
	Tag   string `json:"tag_name"`
	Notes string `json:"body"`
	URL   string `json:"html_url"`
}

type newsSetting struct {
	Off  bool
	At   int64
	Last Release
}

var versionRe = regexp.MustCompile(`^v(\d+)\.(\d+)\.(\d+)$`)

// newer compares two versions like v1.10.0. Anything else is never newer.
func newer(a, b string) bool {
	x, y := versionRe.FindStringSubmatch(a), versionRe.FindStringSubmatch(b)
	if x == nil || y == nil {
		return false
	}
	for i := 1; i < 4; i++ {
		m, _ := strconv.Atoi(x[i])
		n, _ := strconv.Atoi(y[i])
		if m != n {
			return m > n
		}
	}
	return false
}

// loadNews remembers what the last look found.
func (s *Server) loadNews() {
	var n newsSetting
	s.Deploys.Setting("news", &n)
	if !n.Off && newer(n.Last.Tag, s.Version) {
		s.news.Store(&n.Last)
	} else {
		s.news.Store(nil)
	}
}

// checkNews looks once a day. The request says nothing about this server.
func (s *Server) checkNews(ctx context.Context, now time.Time) {
	var n newsSetting
	s.Deploys.Setting("news", &n)
	if n.Off || s.Releases == "" || !versionRe.MatchString(s.Version) || now.Unix()-n.At < 24*3600 {
		return
	}
	if err := s.look(ctx, n); err != nil {
		slog.Warn("new versions", "err", err)
	}
}

func (s *Server) look(ctx context.Context, n newsSetting) error {
	n.At = time.Now().Unix()
	if err := s.Deploys.SetSetting("news", n); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, "GET", s.Releases, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "depozo")
	res, err := hookClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return errors.New(res.Status)
	}
	var r Release
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&r); err != nil {
		return err
	}
	if !versionRe.MatchString(r.Tag) || !strings.HasPrefix(r.URL, "http") {
		return errors.New("unexpected answer")
	}
	n.Last = r
	if err := s.Deploys.SetSetting("news", n); err != nil {
		return err
	}
	s.loadNews()
	return nil
}

func (s *Server) saveUpdates(c *Ctx) error {
	var n newsSetting
	s.Deploys.Setting("news", &n)
	if c.Form("do") == "look" {
		if err := s.look(c.Context(), n); err != nil {
			return fail(502, "It did not work: %s", err.Error())
		}
		return c.Go("/-/server#version")
	}
	n.Off = c.Form("on") == ""
	if err := s.Deploys.SetSetting("news", n); err != nil {
		return err
	}
	s.loadNews()
	return c.Go("/-/server#version")
}

// update prepares the change in the background: the page follows it.
func (s *Server) update(c *Ctx) error {
	n := s.news.Load()
	if n == nil {
		return fail(400, "There is no new version")
	}
	if err := s.Deploys.CanUpdate(c.Context()); err != nil {
		return dockerErr(err)
	}
	if s.busy.CompareAndSwap(false, true) {
		go func() {
			os.Remove(filepath.Join(s.Data, ci.UpdateError))
			ctx, stop := context.WithTimeout(context.Background(), 15*time.Minute)
			defer stop()
			err := s.Deploys.Update(ctx, n.Tag)
			if err == nil {
				time.Sleep(time.Minute) // Depozo is stopped before the end of this
				err = errors.New("the update did not start")
			}
			slog.Error("update", "err", err)
			os.WriteFile(filepath.Join(s.Data, ci.UpdateError), []byte(err.Error()), 0o600)
			s.busy.Store(false)
		}()
	}
	return c.Go("/-/server/update")
}

// updatePage waits. The new Depozo knows nothing of an update, so it sends the browser on.
func (s *Server) updatePage(c *Ctx) error {
	if !s.busy.Load() {
		return c.Go("/-/server#version")
	}
	return s.ok(c, "updating.html", "Update", map[string]any{"Tab": "server", "Doc": "updates"})
}

// ---- help

// Support opens a public form on GitHub: it only carries the version and the system.
func (s *Server) Support(lang string) string {
	body := tr(lang, "What happened, and what did you expect?") + "\n\n\n\n---\nDepozo " + s.Version + ", " + runtime.GOOS + "/" + runtime.GOARCH
	return "https://github.com/williamloree/Depozo/issues/new?body=" + url.QueryEscape(body)
}

// Help is the chapter of the documentation about the page being read.
func (s *Server) Help(lang, chapter string) string {
	base := "https://williamloree.github.io/Depozo/"
	if lang == "fr" {
		base += "fr/"
	}
	if chapter != "" {
		base += chapter + ".html"
	}
	return base
}

// News is the new version, for the menu.
func (s *Server) News() *Release { return s.news.Load() }
