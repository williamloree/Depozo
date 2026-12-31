package server

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/williamloree/depozo/internal/ci"
	"github.com/williamloree/depozo/internal/store"
)

// ---- variables

func (s *Server) varsTab(c *Ctx, e store.Env) error {
	vars, err := s.Deploys.Open(e.Vars)
	if err != nil {
		return err
	}
	var sealed []byte
	if err := s.DB.QueryRow("SELECT vars FROM repos WHERE id = ?", c.Repo.ID).Scan(&sealed); err != nil {
		return err
	}
	shared, err := s.Deploys.Open(sealed)
	if err != nil {
		return err
	}
	dbs, err := s.Deploys.Databases(e.ID)
	if err != nil {
		return err
	}
	return s.tab(c, e, "vars", "Variables", map[string]any{"Doc": "variables", "Vars": vars, "Shared": shared, "Databases": dbs})
}

func (s *Server) saveVars(c *Ctx, e store.Env) error {
	if err := s.canRun(c); err != nil {
		return err
	}
	vars, err := s.readVars(c)
	if err != nil {
		return err
	}
	if _, err := s.DB.Exec("UPDATE envs SET vars = ? WHERE id = ?", vars, e.ID); err != nil {
		return err
	}
	if err := s.start(c, e); err != nil {
		return err
	}
	return c.Go(envPath(c.Repo, e))
}

// saveShared changes the variables of the whole project. Each environment reads them at its next deployment.
func (s *Server) saveShared(c *Ctx) error {
	vars, err := s.readVars(c)
	if err != nil {
		return err
	}
	if _, err := s.DB.Exec("UPDATE repos SET vars = ? WHERE id = ?", vars, c.Repo.ID); err != nil {
		return err
	}
	if e := c.Form("env"); envRe.MatchString(e) {
		return c.Go("/" + c.Repo.Name + "/env/" + e + "/vars#shared")
	}
	return c.Go("/" + c.Repo.Name)
}

// ---- domains

// domainView adds what the DNS says now.
type domainView struct {
	store.Domain
	URL   string
	State string // ready, waiting or empty when it cannot be known
}

func lookup(ctx context.Context, host string) []net.IP {
	ctx, stop := context.WithTimeout(ctx, 2*time.Second)
	defer stop()
	ips, _ := net.DefaultResolver.LookupIP(ctx, "ip", host)
	slices.SortFunc(ips, func(a, b net.IP) int { return len(a.To4()) - len(b.To4()) })
	slices.Reverse(ips) // IPv4 first
	return ips
}

func (s *Server) domainsTab(c *Ctx, e store.Env) error {
	list, err := s.DB.Domains("WHERE env_id = ? ORDER BY main DESC, id", e.ID)
	if err != nil {
		return err
	}
	here, local := "", s.Apps == nil || under(s.Apps.Hostname(), "localhost")
	var mine []net.IP
	if !local {
		if mine = lookup(c.Context(), s.base.Hostname()); len(mine) > 0 {
			here = mine[0].String()
		}
	}
	out := make([]domainView, len(list))
	var wg sync.WaitGroup
	for i, d := range list {
		out[i] = domainView{Domain: d, URL: s.Deploys.Address(store.Env{Domain: d.Host})}
		if here == "" {
			continue
		}
		wg.Go(func() {
			out[i].State = "waiting"
			for _, ip := range lookup(c.Context(), d.Host) {
				if slices.ContainsFunc(mine, ip.Equal) {
					out[i].State = "ready"
				}
			}
		})
	}
	wg.Wait()
	auto := e
	auto.Domain = ""
	return s.tab(c, e, "domains", "Domains", map[string]any{"Doc": "domains", "Domains": out, "Auto": s.Deploys.Address(auto), "Here": here, "Local": local})
}

// moved deploys again when the application was told its own address.
func (s *Server) moved(c *Ctx, e store.Env) error {
	if s.Deploys.KnowsAddress(e) && !e.Stopped && s.canRun(c) == nil {
		if err := s.start(c, e); err != nil {
			return err
		}
	}
	return c.Go(envPath(c.Repo, e) + "/domains")
}

func (s *Server) addDomain(c *Ctx, e store.Env) error {
	if s.Apps == nil {
		return fail(400, "Environments are off: set DEPOZO_APPS on the server")
	}
	d := strings.ToLower(strings.TrimSuffix(c.Form("host"), "."))
	if !(domainRe.MatchString(d) || under(s.Apps.Hostname(), "localhost") && hostRe.MatchString(strings.TrimSuffix(d, ".localhost")) && strings.HasSuffix(d, ".localhost")) ||
		d == s.base.Hostname() || under(d, s.Apps.Hostname()) || s.PagesDomain != "" && under(d, s.PagesDomain) {
		return fail(400, "This domain cannot be used: give a full name that points to this server, like app.example.com")
	}
	_, err := s.DB.Exec("INSERT INTO domains(env_id, host, main, redirect) SELECT ?1, ?2, NOT EXISTS (SELECT 1 FROM domains WHERE env_id = ?1 AND main = 1), ?3 AND EXISTS (SELECT 1 FROM domains WHERE env_id = ?1 AND main = 1)",
		e.ID, d, c.Form("redirect") != "")
	if store.IsUnique(err) {
		return fail(409, "This address is already used by another environment")
	} else if err != nil {
		return err
	}
	if e.Domain == "" {
		return s.moved(c, e)
	}
	return c.Go(envPath(c.Repo, e) + "/domains")
}

func (s *Server) changeDomain(c *Ctx, e store.Env) error {
	id, change := c.Int("id"), false
	err := s.DB.Tx(func(tx *sql.Tx) error {
		var main bool
		if err := tx.QueryRow("SELECT main FROM domains WHERE id = ? AND env_id = ?", id, e.ID).Scan(&main); err != nil {
			return err
		}
		var err error
		switch do := c.Form("do"); {
		case do == "main":
			change = !main
			if _, err = tx.Exec("UPDATE domains SET main = 0 WHERE env_id = ?", e.ID); err == nil {
				_, err = tx.Exec("UPDATE domains SET main = 1, redirect = 0 WHERE id = ?", id)
			}
		case do == "serve" || do == "redirect" && !main:
			_, err = tx.Exec("UPDATE domains SET redirect = ? WHERE id = ?", do == "redirect", id)
		case do == "delete":
			change = main
			if _, err = tx.Exec("DELETE FROM domains WHERE id = ?", id); err == nil && main {
				_, err = tx.Exec("UPDATE domains SET main = 1 WHERE id = (SELECT MIN(id) FROM domains WHERE env_id = ? AND redirect = 0)", e.ID)
			}
		default:
			err = errNotFound
		}
		return err
	})
	if err != nil {
		return err
	}
	if change {
		return s.moved(c, e)
	}
	return c.Go(envPath(c.Repo, e) + "/domains")
}

// ---- metrics

func (s *Server) metricsTab(c *Ctx, e store.Env) error {
	charts, hours, err := s.charts(c, e.ID, 0, 0)
	if err != nil {
		return err
	}
	return s.tab(c, e, "metrics", "Monitoring", map[string]any{"Doc": "monitoring", "Charts": charts, "Hours": hours})
}

// charts reads the chosen period. Without a total, the scale follows the values.
func (s *Server) charts(c *Ctx, env, memory, disk int64) ([]chart, int, error) {
	hours, step := 24, int64(300)
	switch c.R.URL.Query().Get("h") {
	case "1":
		hours, step = 1, 60
	case "168":
		hours, step = 168, 1800
	}
	to := store.Now()
	from := to - int64(hours)*3600
	points, err := s.Deploys.Points(env, from, step)
	if err != nil {
		return nil, hours, err
	}
	pick := func(title, unit string, top float64, get func(ci.Point) float64) chart {
		return newChart(tr(c.Lang, title), unit, top, points, get, from, to, step)
	}
	top := 0.0
	if env == 0 {
		top = 100
	}
	out := []chart{
		pick("Processor", "percent", top, func(p ci.Point) float64 { return p.CPU }),
		pick("Memory", "byte", float64(memory), func(p ci.Point) float64 { return float64(p.Memory) }),
	}
	if env == 0 {
		out = append(out, pick("Disk", "byte", float64(disk), func(p ci.Point) float64 { return float64(p.Disk) }))
	}
	return out, hours, nil
}

// ---- tasks

type taskView struct {
	store.Task
	Last *store.TaskRun
}

func (s *Server) tasksTab(c *Ctx, e store.Env) error {
	list, err := store.List(s.DB, store.ScanTask, store.TaskQuery+"WHERE t.env_id = ? ORDER BY t.id", e.ID)
	if err != nil {
		return err
	}
	runs, err := store.List(s.DB, store.ScanTaskRun, store.TaskRunQuery+"WHERE task_id IN (SELECT id FROM tasks WHERE env_id = ?) ORDER BY id DESC LIMIT 30", e.ID)
	if err != nil {
		return err
	}
	edit, _ := strconv.ParseInt(c.R.URL.Query().Get("edit"), 10, 64)
	form := store.Task{Cron: "0 3 * * *"}
	names := map[int64]string{}
	out := make([]taskView, len(list))
	for i, t := range list {
		out[i], names[t.ID] = taskView{Task: t}, t.Name
		if j := slices.IndexFunc(runs, func(r store.TaskRun) bool { return r.TaskID == t.ID }); j >= 0 {
			out[i].Last = &runs[j]
		}
		if t.ID == edit {
			form = t
		}
	}
	var services []string
	v, _, err := s.view(c, e)
	if err != nil {
		return err
	}
	for _, p := range v.Parts {
		if !p.Database && !slices.Contains(services, p.Service) {
			services = append(services, p.Service)
		}
	}
	if form.Service != "" && !slices.Contains(services, form.Service) {
		services = append(services, form.Service)
	}
	return s.tab(c, e, "tasks", "Tasks", map[string]any{"Doc": "tasks", "Tasks": out, "Runs": runs, "Names": names, "Form": form, "Services": services, "Clock": time.Now().Format("15:04 MST")})
}

func (s *Server) saveTask(c *Ctx, e store.Env) error {
	t := store.Task{Name: c.Form("name"), Service: c.Form("service"), Command: strings.TrimSpace(strings.ReplaceAll(c.R.FormValue("command"), "\r\n", "\n")), Cron: c.Form("cron")}
	if t.Name == "" || len(t.Name) > 100 || t.Command == "" || len(t.Command) > 10_000 || strings.Contains(t.Command, "\x00") || len(t.Service) > 25 {
		return fail(400, "Give the task a name and a command")
	}
	cron, err := ci.ParseCron(t.Cron)
	if err != nil {
		return fail(400, "The time is not valid: write five fields, minute hour day month weekday, like 0 3 * * *")
	}
	next := cron.Next(time.Now()).Unix()
	if id, _ := strconv.ParseInt(c.Form("id"), 10, 64); id != 0 {
		_, err = s.DB.Exec("UPDATE tasks SET name = ?, service = ?, command = ?, cron = ?, next_at = ? WHERE id = ? AND env_id = ?", t.Name, t.Service, t.Command, t.Cron, next, id, e.ID)
	} else {
		_, err = s.DB.Exec("INSERT INTO tasks(env_id, name, service, command, cron, next_at) VALUES (?,?,?,?,?,?)", e.ID, t.Name, t.Service, t.Command, t.Cron, next)
	}
	if err != nil {
		return err
	}
	return c.Go(envPath(c.Repo, e) + "/tasks")
}

func (s *Server) changeTask(c *Ctx, e store.Env) error {
	t, err := store.ScanTask(s.DB.QueryRow(store.TaskQuery+"WHERE t.id = ? AND t.env_id = ?", c.Int("id"), e.ID))
	if err != nil {
		return err
	}
	switch c.Form("do") {
	case "run":
		if err := s.canRun(c); err != nil {
			return err
		}
		run, err := s.Deploys.RunTask(c.Context(), t)
		if errors.Is(err, ci.ErrBusy) {
			return fail(409, "This task is already running")
		} else if err != nil {
			return err
		}
		return c.Go(envPath(c.Repo, e) + "/runs/" + strconv.FormatInt(run, 10))
	case "on", "off":
		cron, err := ci.ParseCron(t.Cron)
		if err != nil {
			return err
		}
		if _, err := s.DB.Exec("UPDATE tasks SET enabled = ?, next_at = ? WHERE id = ?", c.Form("do") == "on", cron.Next(time.Now()).Unix(), t.ID); err != nil {
			return err
		}
	case "delete":
		runs, err := store.List(s.DB, store.ScanTaskRun, store.TaskRunQuery+"WHERE task_id = ?", t.ID)
		if err != nil {
			return err
		}
		if _, err := s.DB.Exec("DELETE FROM tasks WHERE id = ?", t.ID); err != nil {
			return err
		}
		for _, r := range runs {
			os.Remove(s.Deploys.TaskLog(r.ID))
		}
	default:
		return errNotFound
	}
	return c.Go(envPath(c.Repo, e) + "/tasks")
}

func (s *Server) taskRun(c *Ctx, e store.Env) (store.TaskRun, error) {
	return store.ScanTaskRun(s.DB.QueryRow(store.TaskRunQuery+"WHERE id = ? AND task_id IN (SELECT id FROM tasks WHERE env_id = ?)", c.Int("id"), e.ID))
}

func (s *Server) taskPage(c *Ctx, e store.Env) error {
	r, err := s.taskRun(c, e)
	if err != nil {
		return err
	}
	t, err := store.ScanTask(s.DB.QueryRow(store.TaskQuery+"WHERE t.id = ?", r.TaskID))
	if err != nil {
		return err
	}
	log, err := os.ReadFile(s.Deploys.TaskLog(r.ID))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	return s.ok(c, "task.html", "Tasks", map[string]any{"Tab": "env:" + e.Name, "Doc": "tasks", "Env": e, "T": t, "R": r, "Done": r.State != "running", "Log": string(log), "From": len(log)})
}

func (s *Server) taskLog(c *Ctx, e store.Env) error {
	r, err := s.taskRun(c, e)
	if err != nil {
		return err
	}
	return sendLog(c, s.Deploys.TaskLog(r.ID), r.State)
}

// ---- backups of one environment

func (s *Server) savesTab(c *Ctx, e store.Env) error {
	list, err := s.Deploys.Saves(c.Context(), e)
	far := ""
	if err != nil {
		far = err.Error()
	}
	dbs, err := s.Deploys.Databases(e.ID)
	if err != nil {
		return err
	}
	return s.tab(c, e, "backups", "Backups", map[string]any{"Doc": "backups", "Saves": list, "Far": far, "Storage": s.Deploys.Bucket() != nil, "Postgres": slices.Contains(dbs, "postgres"), "Hours": dayHours, "Clock": time.Now().Format("15:04 MST")})
}

var dayHours = func() (h []int) {
	for i := range 24 {
		h = append(h, i)
	}
	return h
}()

func (s *Server) saveNow(c *Ctx, e store.Env) error {
	if err := s.canRun(c); err != nil {
		return err
	}
	err := s.Deploys.Save(context.WithoutCancel(c.Context()), e, 5*time.Second)
	if errors.Is(err, ci.ErrNothing) {
		return fail(400, "There is nothing to save here: no database and no folder to keep")
	} else if err != nil {
		return dockerErr(err)
	}
	return c.Go(envPath(c.Repo, e) + "/backups")
}

// readPlan reads an hour, -1 for never, and a number of copies.
func readPlan(c *Ctx) (hour, keep int, err error) {
	hour, bad := strconv.Atoi(c.Form("hour"))
	if bad != nil || hour < -1 || hour > 23 {
		return 0, 0, fail(400, "Give a number between %d and %d", -1, 23)
	}
	keep, bad = strconv.Atoi(c.Form("keep"))
	if bad != nil || keep < 1 || keep > 365 {
		return 0, 0, fail(400, "Give a number between %d and %d", 1, 365)
	}
	return hour, keep, nil
}

func (s *Server) savePlan(c *Ctx, e store.Env) error {
	hour, keep, err := readPlan(c)
	if err != nil {
		return err
	}
	if _, err := s.DB.Exec("UPDATE envs SET save_hour = ?, save_keep = ? WHERE id = ?", hour, keep, e.ID); err != nil {
		return err
	}
	return c.Go(envPath(c.Repo, e) + "/backups")
}

func (s *Server) getSave(c *Ctx, e store.Env) error {
	f, err := s.Deploys.OpenSave(c.Context(), e, c.R.PathValue("file"))
	if err != nil {
		return dockerErr(err)
	}
	defer f.Close()
	c.W.Header().Set("Content-Type", "application/gzip")
	c.W.Header().Set("Content-Disposition", attachment(e.Host+"_"+c.R.PathValue("file")))
	_, err = io.Copy(c.W, f)
	return err
}

func (s *Server) restoreSave(c *Ctx, e store.Env) error {
	if c.Form("confirm") != e.Name {
		return fail(400, "Type the exact name of the environment to replace its data")
	}
	if err := s.canRun(c); err != nil {
		return err
	}
	if err := s.Deploys.Restore(context.WithoutCancel(c.Context()), e, c.R.PathValue("file")); err != nil {
		return dockerErr(err)
	}
	return c.Go(envPath(c.Repo, e) + "/backups")
}
