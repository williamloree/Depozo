package ci

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/williamloree/depozo/internal/store"
)

const (
	taskTime = time.Hour
	keptRuns = 20
)

func (d *Deployer) TaskLog(run int64) string {
	return filepath.Join(d.LogDir, fmt.Sprintf("task-%d.log", run))
}

// runDue starts the tasks whose time has come. What was missed while Depozo was off is not caught up.
func (d *Deployer) runDue(ctx context.Context, now time.Time) {
	list, err := store.List(d.DB, store.ScanTask, store.TaskQuery+"JOIN envs e ON e.id = t.env_id WHERE t.enabled = 1 AND e.stopped = 0 AND t.next_at <= ?", now.Unix())
	if err != nil {
		slog.Error("tasks", "err", err)
	}
	for _, t := range list {
		c, err := ParseCron(t.Cron)
		if err != nil {
			continue
		}
		d.DB.Exec("UPDATE tasks SET next_at = ? WHERE id = ?", c.Next(now).Unix(), t.ID)
		if now.Unix()-t.NextAt > 600 {
			continue
		}
		if _, err := d.RunTask(ctx, t); err != nil && !errors.Is(err, ErrBusy) {
			slog.Error("task", "id", t.ID, "err", err)
		}
	}
}

// RunTask starts a task and returns its run. A task never runs twice at once.
func (d *Deployer) RunTask(ctx context.Context, t store.Task) (int64, error) {
	res, err := d.DB.Exec("INSERT INTO task_runs(task_id, started_at) SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM task_runs WHERE task_id = ? AND state = 'running')", t.ID, store.Now(), t.ID)
	if err != nil {
		return 0, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, ErrBusy
	}
	id, _ := res.LastInsertId()
	go func() {
		ctx, stop := context.WithTimeout(context.WithoutCancel(ctx), taskTime)
		defer stop()
		e, err := store.ScanEnv(d.DB.QueryRow(store.EnvQuery+"WHERE e.id = ?", t.EnvID))
		if err != nil {
			return // deleted meanwhile
		}
		state := "passed"
		if err := d.runTask(ctx, e, t, id); err != nil {
			state = "failed"
			d.Notify("The task %s of %s failed: %s", t.Name, d.Title(e), err.Error())
		}
		d.DB.Exec("UPDATE task_runs SET state = ?, ended_at = ? WHERE id = ?", state, store.Now(), id)
		old, _ := store.List(d.DB, store.ScanTaskRun, store.TaskRunQuery+"WHERE task_id = ? ORDER BY id DESC LIMIT -1 OFFSET ?", t.ID, keptRuns)
		for _, r := range old {
			d.DB.Exec("DELETE FROM task_runs WHERE id = ?", r.ID)
			os.Remove(d.TaskLog(r.ID))
		}
	}()
	return id, nil
}

func (d *Deployer) runTask(ctx context.Context, e store.Env, t store.Task, run int64) error {
	f, err := os.Create(d.TaskLog(run))
	if err != nil {
		return err
	}
	defer f.Close()
	err = d.inContainer(ctx, e, t, f)
	if ctx.Err() == context.DeadlineExceeded {
		err = fmt.Errorf("no end after %v: the command may still be running in its container", taskTime)
	}
	if err != nil {
		fmt.Fprintf(f, "\n✗ %v\n", err)
	}
	return err
}

// inContainer runs the command in the first container of its service that is up.
func (d *Deployer) inContainer(ctx context.Context, e store.Env, t store.Task, w io.Writer) error {
	conf, err := d.settings(e)
	if err != nil {
		return err
	}
	service := t.Service
	if service == "" {
		if err := d.DB.QueryRow("SELECT service FROM deploys WHERE env_id = ? AND live = 1", e.ID).Scan(&service); err != nil {
			return errors.New("no version is online")
		}
	}
	parts, err := d.Status(ctx, e.ID)
	if err != nil {
		return err
	}
	for _, p := range parts[e.ID] {
		if p.Service != service || p.State != "running" {
			continue
		}
		log := newMask(w, conf.hide, maxLog)
		code, err := d.Docker.Exec(ctx, p.ID, log, log, "sh", "-c", t.Command)
		log.Flush()
		if err == nil && code != 0 {
			err = fmt.Errorf("exit code %d", code)
		}
		return err
	}
	return fmt.Errorf("the container %s is not running", service)
}
