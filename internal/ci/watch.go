package ci

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/williamloree/depozo/internal/store"
)

const keptSamples = 7 * 24 * 3600

// watcher remembers the last minute, to measure and to warn only once.
type watcher struct {
	mu      sync.Mutex
	machine Machine
	seen    map[string]mark
	down    map[int64]int // minutes in a row; -1 once told
	full    bool
	saving  sync.Mutex
}

type mark struct {
	used    uint64 // nanoseconds of processor
	in, out uint64 // bytes on the network
	at      time.Time
}

// Minute is called once a minute: measures, tasks and backups.
func (d *Deployer) Minute(ctx context.Context, now time.Time) {
	d.sample(ctx, now)
	if d.Apps == nil {
		return
	}
	d.runDue(ctx, now)
	go func() { // may take long, and must not run twice
		if d.watch.saving.TryLock() {
			defer d.watch.saving.Unlock()
			d.saveDue(ctx, now)
		}
	}()
}

func (d *Deployer) sample(ctx context.Context, now time.Time) {
	w := &d.watch
	w.mu.Lock()
	defer w.mu.Unlock()
	put := func(env int64, cpu float64, memory, disk, in, out int64) {
		if _, err := d.DB.Exec("INSERT OR REPLACE INTO samples(env_id, at, cpu, memory, disk, rx, tx) VALUES (?,?,?,?,?,?,?)", env, now.Unix(), cpu, memory, disk, in, out); err != nil {
			slog.Error("samples", "err", err)
		}
	}
	d.DB.Exec("DELETE FROM samples WHERE at < ?", now.Unix()-keptSamples)
	if m, ok := ReadMachine(d.LogDir); ok {
		if old := w.machine; old.total > 0 && m.total > old.total {
			put(0, float64(m.busy-old.busy)/float64(m.total-old.total)*100, m.MemoryUsed, m.DiskUsed, 0, 0)
		}
		w.machine = m
		if m.DiskTotal > 0 {
			percent := m.DiskUsed * 100 / m.DiskTotal
			if percent >= 90 && !w.full {
				d.Notify("The disk of the server is %d%% full", percent)
			}
			w.full = percent >= 90 || w.full && percent >= 85
		}
	}
	if d.Apps == nil {
		return
	}
	parts, err := d.Status(ctx, 0)
	if err != nil {
		return
	}
	type sum struct {
		cpu     float64
		memory  int64
		in, out int64
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	total, seen, few := map[int64]sum{}, map[string]mark{}, make(chan struct{}, 8)
	for env, list := range parts {
		for _, p := range list {
			if p.State != "running" {
				continue
			}
			wg.Go(func() {
				few <- struct{}{}
				defer func() { <-few }()
				ctx, stop := context.WithTimeout(ctx, 10*time.Second)
				defer stop()
				var u used
				if d.Docker.call(ctx, "GET", "/containers/"+p.ID+"/stats?stream=0&one-shot=1", nil, &u) != nil {
					return
				}
				mu.Lock()
				defer mu.Unlock()
				x, old := total[env], w.seen[p.ID]
				x.memory += u.Memory.Usage - u.Memory.Stats.File
				at := time.Now()
				if t := at.Sub(old.at); !old.at.IsZero() && t > 0 && u.CPU.Usage.Total > old.used {
					x.cpu += float64(u.CPU.Usage.Total-old.used) / float64(t.Nanoseconds()) * 100
				}
				var in, out uint64
				for _, n := range u.Networks {
					in, out = in+n.In, out+n.Out
				}
				if t := at.Sub(old.at).Seconds(); !old.at.IsZero() && t > 0 && in >= old.in && out >= old.out {
					x.in += int64(float64(in-old.in) / t)
					x.out += int64(float64(out-old.out) / t)
				}
				total[env], seen[p.ID] = x, mark{u.CPU.Usage.Total, in, out, at}
			})
		}
	}
	wg.Wait()
	first := w.seen == nil
	w.seen = seen
	if !first {
		for env, x := range total {
			put(env, x.cpu, x.memory, 0, x.in, x.out)
		}
	}
	d.checkDown(parts)
}

// checkDown tells once when an application has been down for two minutes, and once when it is back.
func (d *Deployer) checkDown(parts map[int64][]Part) {
	envs, err := store.List(d.DB, store.ScanEnv, store.EnvQuery+"WHERE e.stopped = 0 AND EXISTS (SELECT 1 FROM deploys WHERE env_id = e.id AND live = 1) AND NOT EXISTS (SELECT 1 FROM deploys WHERE env_id = e.id AND state = 'running')")
	if err != nil {
		return
	}
	w := &d.watch
	next := map[int64]int{}
	for _, e := range envs {
		n := w.down[e.ID]
		if Up(parts[e.ID]) {
			if n < 0 {
				d.Notify("%s is online again", d.Title(e))
			}
			continue
		}
		if n >= 0 {
			if n++; n == 2 {
				d.Notify("%s is down", d.Title(e))
				n = -1
			}
		}
		next[e.ID] = n
	}
	w.down = next
}

// Up reports whether every container runs. A backup freezes them for a moment.
func Up(parts []Part) bool {
	return len(parts) > 0 && !slices.ContainsFunc(parts, func(p Part) bool { return p.State != "running" && p.State != "paused" })
}

// Point is an average over a few minutes.
type Point struct {
	At           int64
	CPU          float64
	Memory, Disk int64
	In, Out      int64 // bytes per second, applications only
	Env          int64
}

// Points covers the time since from, one point per step. Env 0 is the machine.
func (d *Deployer) Points(env, from, step int64) ([]Point, error) {
	return store.List(d.DB, func(s store.Scanner) (Point, error) {
		var p Point
		return p, s.Scan(&p.At, &p.CPU, &p.Memory, &p.Disk, &p.In, &p.Out, &p.Env)
	}, pointQuery+"WHERE env_id = ?2 AND at >= ?3 GROUP BY 1 ORDER BY 1", step, env, from)
}

const pointQuery = "SELECT at / ?1 * ?1, AVG(cpu), CAST(AVG(memory) AS INTEGER), CAST(AVG(disk) AS INTEGER), CAST(AVG(rx) AS INTEGER), CAST(AVG(tx) AS INTEGER), env_id FROM samples "

// EnvPoints is the same for every environment at once.
func (d *Deployer) EnvPoints(from, step int64) ([]Point, error) {
	return store.List(d.DB, func(s store.Scanner) (Point, error) {
		var p Point
		return p, s.Scan(&p.At, &p.CPU, &p.Memory, &p.Disk, &p.In, &p.Out, &p.Env)
	}, pointQuery+"WHERE env_id <> 0 AND at >= ?2 GROUP BY 1, env_id ORDER BY 1", step, from)
}

// Host is what Docker says of the machine.
type Host struct {
	Name            string
	OperatingSystem string
	KernelVersion   string
	Architecture    string
	NCPU            int
}

func (d *Deployer) About(ctx context.Context) (h Host, err error) {
	ctx, stop := context.WithTimeout(ctx, 3*time.Second)
	defer stop()
	return h, d.Docker.call(ctx, "GET", "/info", nil, &h)
}

// Space is what Docker keeps on the disk, for the whole machine.
type Space struct{ Images, Containers, Volumes, Cache int64 }

func (d *Deployer) Space(ctx context.Context) (Space, error) {
	var df struct {
		LayersSize int64
		Containers []struct{ SizeRw int64 }
		Volumes    []struct{ UsageData struct{ Size int64 } }
		BuildCache []struct {
			Size   int64
			Shared bool
		}
	}
	err := d.Docker.call(ctx, "GET", "/system/df", nil, &df)
	s := Space{Images: df.LayersSize}
	for _, c := range df.Containers {
		s.Containers += c.SizeRw
	}
	for _, v := range df.Volumes {
		s.Volumes += max(0, v.UsageData.Size)
	}
	for _, c := range df.BuildCache {
		if !c.Shared {
			s.Cache += c.Size
		}
	}
	return s, err
}

// Tidy removes the images of Depozo that no environment can come back to, and nothing else on the machine.
func (d *Deployer) Tidy(ctx context.Context) error {
	if err := d.lock(ctx, 5*time.Second); err != nil {
		return err
	}
	defer d.work.Unlock()
	kept := map[string]bool{}
	envs, err := store.List(d.DB, store.ScanEnv, store.EnvQuery)
	if err != nil {
		return err
	}
	for _, e := range envs {
		versions, err := d.Versions(e.ID)
		if err != nil {
			return err
		}
		for _, x := range versions {
			m := map[string]string{}
			json.Unmarshal([]byte(x.Images), &m)
			for _, i := range m {
				kept[i] = true
			}
		}
	}
	var all []struct{ RepoTags []string }
	if err := d.Docker.call(ctx, "GET", "/images/json", nil, &all); err != nil {
		return err
	}
	for _, i := range all {
		for _, t := range i.RepoTags {
			if strings.HasPrefix(t, "depozo-app/"+d.Label+"-e") && !kept[t] {
				d.Docker.call(ctx, "DELETE", "/images/"+t, nil, nil)
			}
		}
	}
	f, _ := json.Marshal(map[string][]string{"label": {"depozo.app=" + d.Label}, "dangling": {"true"}})
	return d.Docker.call(ctx, "POST", "/images/prune?filters="+url.QueryEscape(string(f)), nil, nil)
}

// DropCache empties Docker's build cache, which every program on the machine shares.
func (d *Deployer) DropCache(ctx context.Context) error {
	return d.Docker.call(ctx, "POST", "/build/prune?all=1", nil, nil)
}

// Halt stops a container behind Depozo's back, for the tests.
func (d *Docker) Halt(ctx context.Context, id string) error {
	return d.call(ctx, "POST", "/containers/"+id+"/stop?t=1", nil, nil)
}
