package server

import (
	"cmp"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/williamloree/depozo/internal/auth"
	"github.com/williamloree/depozo/internal/ci"
	"github.com/williamloree/depozo/internal/store"
)

// These pages look at every project at once.
func (s *Server) homeRoutes() []route {
	return []route{
		{"GET /-/home", member, false, s.dashboard},
		{"GET /-/services", member, false, s.servicesPage},
		{"GET /-/monitoring", owner, false, s.monitoring},
		{"GET /-/schedules", owner, false, s.schedules},
		{"POST /-/schedules", owner, false, s.addSchedule},
		{"POST /-/name", owner, false, s.saveName},
		{"POST /-/theme", public, false, s.saveTheme},
		{"GET /-/mcp", member, false, func(c *Ctx) error {
			return s.ok(c, "mcp.html", "MCP", map[string]any{"Tab": "mcp", "Doc": "mcp"})
		}},
	}
}

// ---- the name at the top, and the colours

type nameSetting struct{ Name string }

// Org is the name the owner gave to this place.
func (s *Server) Org() string {
	n := nameSetting{"Depozo"}
	s.Deploys.Setting("name", &n)
	return n.Name
}

func (s *Server) saveName(c *Ctx) error {
	n := nameSetting{c.Form("name")}
	if n.Name == "" || len(n.Name) > 60 {
		return fail(400, "Give a name of 60 characters at most")
	}
	if err := s.Deploys.SetSetting("name", n); err != nil {
		return err
	}
	return c.Go(cameFrom(c))
}

// cameFrom is the page of this site that holds the form, never another site.
func cameFrom(c *Ctx) string {
	u, err := url.Parse(c.R.Referer())
	if err != nil || !strings.HasPrefix(u.Path, "/") || strings.HasPrefix(u.Path, "//") || strings.Contains(u.Path, "\\") {
		return "/"
	}
	return u.EscapedPath()
}

func (s *Server) saveTheme(c *Ctx) error {
	http.SetCookie(c.W, &http.Cookie{Name: "theme", Value: c.Form("theme"), Path: "/", MaxAge: 365 * 24 * 3600, HttpOnly: true, Secure: s.base.Scheme == "https", SameSite: http.SameSiteLaxMode})
	return c.Go(cameFrom(c))
}

// Clock is the time of the server, for the top of each page.
func (s *Server) Clock() time.Time { return time.Now() }

// ---- every service

// service is an environment with its project, for pages that show them all.
type service struct {
	EnvView
	Project      string
	Write, Admin bool
}

// services lists what this person may see, without asking Docker.
func (s *Server) services(c *Ctx) ([]service, error) {
	repos, err := s.repos(c.U)
	if err != nil {
		return nil, err
	}
	var out []service
	for _, r := range repos {
		envs, err := s.Envs(r.ID)
		if err != nil {
			return nil, err
		}
		lv := auth.LevelOf(s.DB, r, c.U)
		for _, v := range envs {
			out = append(out, service{v, r.Name, lv >= auth.Write, lv >= auth.Admin})
		}
	}
	return out, nil
}

// now is the same list, with what Docker sees.
func (s *Server) now(c *Ctx) ([]service, string, error) {
	list, err := s.services(c)
	views := make([]EnvView, len(list))
	for i, v := range list {
		views[i] = v.EnvView
	}
	warn := s.watch(c.Context(), views)
	for i := range list {
		list[i].EnvView = views[i]
	}
	return list, warn, err
}

func (s *Server) servicesPage(c *Ctx) error {
	list, warn, err := s.now(c)
	if err != nil {
		return err
	}
	slices.SortStableFunc(list, func(a, b service) int { return cmp.Compare(lastAt(b), lastAt(a)) })
	return s.ok(c, "services.html", "Services", map[string]any{"Tab": "services", "Doc": "environments", "Services": list, "Warn": warn})
}

func lastAt(v service) int64 {
	if v.Last == nil {
		return 0
	}
	return v.Last.CreatedAt
}

type deployLine struct {
	store.Deploy
	Project, Env string
}

func (s *Server) dashboard(c *Ctx) error {
	list, warn, err := s.now(c)
	if err != nil {
		return err
	}
	repos, err := s.repos(c.U)
	if err != nil {
		return err
	}
	state, names, ids := map[string]int{}, map[int64]service{}, []string{"0"}
	for _, v := range list {
		k := v.State
		switch k {
		case "down":
			k = "failed"
		case "waiting":
			k = "stopped"
		}
		state[k]++
		names[v.ID] = v
		ids = append(ids, strconv.FormatInt(v.ID, 10))
	}
	mine := "WHERE d.env_id IN (" + strings.Join(ids, ",") + ") " // numbers from our own database
	recent, err := store.List(s.DB, store.ScanDeploy, store.DeployQuery+mine+"ORDER BY d.id DESC LIMIT 10")
	if err != nil {
		return err
	}
	var week, before int
	const day = 24 * 3600
	if err := s.DB.QueryRow("SELECT COUNT(*) FILTER (WHERE d.created_at >= ?1 - 7*86400), COUNT(*) FILTER (WHERE d.created_at < ?1 - 7*86400) FROM deploys d "+mine+"AND d.created_at >= ?1 - 14*86400", store.Now()).Scan(&week, &before); err != nil {
		return err
	}
	lines := make([]deployLine, len(recent))
	for i, d := range recent {
		lines[i] = deployLine{d, names[d.EnvID].Project, names[d.EnvID].Name}
	}
	return s.ok(c, "dashboard.html", "Home", map[string]any{"Tab": "home", "Projects": len(repos), "Services": len(list), "Week": week, "Before": before, "State": state, "Recent": lines, "Warn": warn})
}

// ---- monitoring

// most is how many colours stay easy to tell apart; the others are added up.
const most = 7

func (s *Server) monitoring(c *Ctx) error {
	p := s.period(c, 0)
	m, ok := ci.ReadMachine(s.Data)
	points, err := s.Deploys.Points(0, p.From, p.Step)
	if err != nil {
		return err
	}
	list, err := s.services(c)
	if err != nil {
		return err
	}
	each, err := s.Deploys.EnvPoints(p.From, p.Step)
	if err != nil {
		return err
	}
	charts := s.charts(c, p, points, max(1, m.MemoryTotal), max(1, m.DiskTotal))
	apps := s.appCharts(c, p, list, each)
	data := map[string]any{"Tab": "monitoring", "Doc": "monitoring", "M": m, "Known": ok, "Hours": p.Hours, "Charts": []chart{charts[0], apps[0], charts[1], apps[1], charts[2], apps[2]}}
	data["CPU"] = -1.0
	if n := len(points); n > 0 && store.Now()-points[n-1].At < p.Step+120 {
		data["CPU"] = points[n-1].CPU
	}
	host, err := s.Deploys.About(c.Context())
	if err != nil {
		host.Name = s.base.Hostname()
	}
	data["Host"] = host
	return s.ok(c, "monitoring.html", "Monitoring", data)
}

// appCharts stacks the services, the same colour for the same service everywhere.
func (s *Server) appCharts(c *Ctx, p span, list []service, each []ci.Point) []chart {
	names := map[int64]string{}
	for _, v := range list {
		names[v.ID] = v.Project + " / " + v.Name
	}
	var at []int64
	col, weight := map[int64]int{}, map[int64]float64{}
	for _, x := range each {
		if len(at) == 0 || at[len(at)-1] != x.At {
			at = append(at, x.At)
			col[x.At] = len(at) - 1
		}
		if names[x.Env] != "" {
			weight[x.Env] += float64(x.Memory)
		}
	}
	var ids []int64
	for id := range weight {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(a, b int64) int { return cmp.Or(cmp.Compare(weight[b], weight[a]), cmp.Compare(a, b)) })
	rest := len(ids) > most
	ids = ids[:min(most, len(ids))]
	slices.Sort(ids)
	draw := func(title, unit string, get func(ci.Point) float64) chart {
		lines, slot := make([]series, 0, most+1), map[int64]int{}
		for i, id := range ids {
			lines, slot[id] = append(lines, series{Name: names[id], Slot: i + 1, v: make([]float64, len(at))}), i
		}
		if rest {
			lines = append(lines, series{Name: tr(c.Lang, "Others"), v: make([]float64, len(at))})
		}
		for _, x := range each {
			i, ok := slot[x.Env]
			if !ok {
				if !rest || names[x.Env] == "" {
					continue
				}
				i = len(lines) - 1
			}
			lines[i].v[col[x.At]] += get(x)
		}
		if len(lines) == 0 {
			at = nil
		}
		return newChart(chart{Title: tr(c.Lang, title), Unit: unit, Stacked: true}, p, at, lines)
	}
	in, out := make([]float64, len(at)), make([]float64, len(at))
	for _, x := range each {
		in[col[x.At]] += float64(x.In)
		out[col[x.At]] += float64(x.Out)
	}
	net := network(c, p, at, in, out)
	return []chart{
		draw("Processor of the services", "percent", func(x ci.Point) float64 { return x.CPU }),
		draw("Memory of the services", "byte", func(x ci.Point) float64 { return float64(x.Memory) }),
		net,
	}
}

// ---- schedules

type scheduleLine struct {
	taskView
	Project, Env string
}

func (s *Server) schedules(c *Ctx) error {
	list, err := s.services(c)
	if err != nil {
		return err
	}
	names := map[int64]service{}
	for _, v := range list {
		names[v.ID] = v
	}
	tasks, err := store.List(s.DB, store.ScanTask, store.TaskQuery+"ORDER BY t.enabled DESC, t.next_at")
	if err != nil {
		return err
	}
	lines := make([]scheduleLine, len(tasks))
	for i, t := range tasks {
		lines[i] = scheduleLine{taskView{Task: t}, names[t.EnvID].Project, names[t.EnvID].Name}
		if r, err := store.ScanTaskRun(s.DB.QueryRow(store.TaskRunQuery+"WHERE task_id = ? ORDER BY id DESC LIMIT 1", t.ID)); err == nil {
			lines[i].Last = &r
		}
	}
	return s.ok(c, "schedules.html", "Schedules", map[string]any{"Tab": "schedules", "Doc": "tasks", "Tasks": lines, "Services": list, "Clock": time.Now().Format("15:04 MST")})
}

func (s *Server) addSchedule(c *Ctx) error {
	id, _ := strconv.ParseInt(c.Form("env"), 10, 64)
	e, err := store.ScanEnv(s.DB.QueryRow(store.EnvQuery+"WHERE e.id = ?", id))
	if err != nil {
		return fail(400, "Choose a service")
	}
	if c.Repo, err = s.DB.RepoByID(e.RepoID); err != nil {
		return err
	}
	return s.saveTask(c, e)
}

// Percent is how full something is, for the bars.
func (s *Server) Percent(used, total int64) string {
	if total <= 0 {
		return "0"
	}
	return fmt.Sprintf("%.1f", float64(used)/float64(total)*100)
}
