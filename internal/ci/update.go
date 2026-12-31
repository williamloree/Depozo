package ci

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type raw = map[string]json.RawMessage

// self is the container Depozo runs in, as Docker describes it.
type self struct {
	ID         string `json:"Id"`
	Name       string
	Image      string
	Config     raw
	HostConfig raw
	Mounts     []struct{ Type, Name, Destination string }
	Networks   struct {
		Networks map[string]struct {
			Aliases    []string
			IPAMConfig json.RawMessage
		}
	} `json:"NetworkSettings"`
}

func (c self) image() (ref string) { json.Unmarshal(c.Config["Image"], &ref); return ref }

// Why an update cannot be done from the page.
var (
	ErrNoContainer = errors.New("Depozo cannot see its own container")
	ErrManaged     = errors.New("another program manages this container")
	ErrOwnImage    = errors.New("this image was built here")
)

// CanUpdate returns nil when Depozo is able to replace its own container.
func (d *Deployer) CanUpdate(ctx context.Context) error {
	_, err := d.own(ctx)
	return err
}

func (d *Deployer) own(ctx context.Context) (c self, err error) {
	ctx, stop := context.WithTimeout(ctx, 3*time.Second)
	defer stop()
	host, _ := os.Hostname() // the container's id, unless someone chose another name
	if d.Docker.call(ctx, "GET", "/containers/"+host+"/json", nil, &c) != nil || !strings.HasPrefix(c.ID, host) {
		return c, ErrNoContainer
	}
	labels := map[string]string{}
	json.Unmarshal(c.Config["Labels"], &labels)
	if string(c.HostConfig["AutoRemove"]) == "true" || labels["com.docker.swarm.service.name"] != "" || strings.Contains(labels["com.docker.compose.project.working_dir"], "dokploy") {
		return c, ErrManaged
	}
	if repo, _ := splitRef(c.image()); !strings.HasSuffix(strings.ToLower(repo), "/depozo") {
		return c, ErrOwnImage
	}
	return c, nil
}

func splitRef(ref string) (repo, tag string) {
	ref, _, _ = strings.Cut(ref, "@")
	if i := strings.LastIndex(ref, ":"); i > strings.LastIndex(ref, "/") {
		return ref[:i], ref[i+1:]
	}
	return ref, "latest"
}

// nextRef keeps "latest", so that a compose file stays true.
func nextRef(ref, version string) string {
	repo, tag := splitRef(ref)
	if tag != "latest" {
		tag = version
	}
	return repo + ":" + tag
}

// Update downloads a version, then leaves the rest to a small container, because Depozo has to stop.
func (d *Deployer) Update(ctx context.Context, version string) error {
	c, err := d.own(ctx)
	if err != nil {
		return err
	}
	if err := d.lock(ctx, 5*time.Second); err != nil {
		return err
	}
	defer d.work.Unlock()
	ref := nextRef(c.image(), version)
	if err := d.Docker.call(ctx, "GET", "/version", nil, nil); err != nil {
		return err
	}
	if err := d.Docker.Pull(ctx, ref); err != nil {
		return err
	}
	// The image of today does the work: it is known to run.
	body := map[string]any{
		"Image": c.Image, "Cmd": []string{"replace", c.ID, ref}, "Env": []string{"DEPOZO_DATA=" + filepath.Dir(d.LogDir)}, "Healthcheck": map[string]any{"Test": []string{"NONE"}},
		"HostConfig": map[string]any{"VolumesFrom": []string{c.ID}, "NetworkMode": "none", "AutoRemove": true},
	}
	var out struct{ ID string }
	if err := d.Docker.call(ctx, "POST", "/containers/create", body, &out); err != nil {
		return err
	}
	return d.Docker.call(ctx, "POST", "/containers/"+out.ID+"/start", nil, nil)
}

// UpdateError is the file that explains the last failed update.
const UpdateError = "update-error.txt"

// Replace runs in the small container: it puts a new version in place of the container id,
// and puts the old one back with its database when the new one is not healthy.
func Replace(ctx context.Context, docker *Docker, data, id, ref string, log io.Writer) error {
	note := filepath.Join(data, UpdateError)
	os.Remove(note)
	var old self
	if err := docker.call(ctx, "GET", "/containers/"+id+"/json", nil, &old); err != nil {
		return err
	}
	body, others, err := successor(ctx, docker, old, ref)
	if err != nil {
		return errors.Join(err, os.WriteFile(note, []byte(err.Error()), 0o600))
	}
	name := strings.TrimPrefix(old.Name, "/")
	fmt.Fprintln(log, "stopping", name)
	if err := docker.call(ctx, "POST", "/containers/"+id+"/stop?t=30", nil, nil); err != nil {
		return err
	}
	fresh := ""
	err = func() error {
		if err := copyDB(data, "depozo.db", "before-update.db"); err != nil {
			return err
		}
		if err := docker.call(ctx, "POST", "/containers/"+id+"/rename?name="+name+"-old", nil, nil); err != nil {
			return err
		}
		var out struct{ ID string }
		if err := docker.call(ctx, "POST", "/containers/create?name="+name, body, &out); err != nil {
			return err
		}
		fresh = out.ID
		for net, end := range others {
			if err := docker.call(ctx, "POST", "/networks/"+net+"/connect", map[string]any{"Container": fresh, "EndpointConfig": end}, nil); err != nil {
				return err
			}
		}
		fmt.Fprintln(log, "starting", ref)
		if err := docker.call(ctx, "POST", "/containers/"+fresh+"/start", nil, nil); err != nil {
			return err
		}
		return healthy(ctx, docker, fresh)
	}()
	if err == nil {
		fmt.Fprintln(log, "done")
		return docker.call(ctx, "DELETE", "/containers/"+id, nil, nil) // its volumes now belong to the new one
	}
	fmt.Fprintln(log, "going back:", err)
	why := os.WriteFile(note, []byte(err.Error()), 0o600)
	if fresh != "" {
		if e := docker.call(ctx, "DELETE", "/containers/"+fresh+"?force=1", nil, nil); e != nil {
			err = errors.Join(err, e)
		}
		if e := copyDB(data, "before-update.db", "depozo.db"); e != nil {
			err = errors.Join(err, e)
		}
	}
	docker.call(ctx, "POST", "/containers/"+id+"/rename?name="+name, nil, nil) // fails when it was not renamed yet
	return errors.Join(err, why, docker.call(ctx, "POST", "/containers/"+id+"/start", nil, nil))
}

func healthy(ctx context.Context, docker *Docker, id string) error {
	for start := time.Now(); time.Since(start) < 3*time.Minute; time.Sleep(time.Second) {
		var c containerState
		if err := docker.call(ctx, "GET", "/containers/"+id+"/json", nil, &c); err != nil {
			return err
		}
		if !c.State.Running || c.RestartCount > 0 {
			return fmt.Errorf("the new version stopped (exit code %d)", c.State.ExitCode)
		}
		h := c.State.Health
		if h == nil && time.Since(start) > 20*time.Second || h != nil && h.Status == "healthy" {
			return nil
		}
		if h != nil && h.Status == "unhealthy" {
			break
		}
	}
	return errors.New("the new version does not answer")
}

// copyDB copies the database with the changes SQLite has not merged yet.
func copyDB(data, from, to string) error {
	for _, end := range []string{"", "-wal", "-shm"} {
		if err := os.Remove(filepath.Join(data, to+end)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if end == "-shm" { // SQLite makes it again
			continue
		}
		src, err := os.Open(filepath.Join(data, from+end))
		if end != "" && errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		dst, err := os.OpenFile(filepath.Join(data, to+end), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err == nil {
			_, err = io.Copy(dst, src)
			err = errors.Join(err, dst.Sync(), dst.Close())
		}
		if err := errors.Join(err, src.Close()); err != nil {
			return err
		}
	}
	return nil
}

// successor describes the same container with another image. What came from the old image is left out.
func successor(ctx context.Context, docker *Docker, old self, ref string) (body raw, others map[string]any, err error) {
	var img struct{ Config raw }
	if err := docker.call(ctx, "GET", "/images/"+old.Image+"/json", nil, &img); err != nil {
		return nil, nil, err
	}
	body = raw{}
	set := func(m raw, k string, v any) {
		b, _ := json.Marshal(v)
		m[k] = b
	}
	for k, v := range old.Config {
		if string(v) != string(img.Config[k]) {
			body[k] = v
		}
	}
	delete(body, "MacAddress")
	var host string
	if json.Unmarshal(body["Hostname"], &host); strings.HasPrefix(old.ID, host) {
		delete(body, "Hostname") // Docker gives the new one its own
	}
	var env, imgEnv []string
	json.Unmarshal(old.Config["Env"], &env)
	json.Unmarshal(img.Config["Env"], &imgEnv)
	set(body, "Env", slices.DeleteFunc(env, func(v string) bool { return slices.Contains(imgEnv, v) }))
	labels, imgLabels := map[string]string{}, map[string]string{}
	json.Unmarshal(old.Config["Labels"], &labels)
	json.Unmarshal(img.Config["Labels"], &imgLabels)
	for k, v := range imgLabels {
		if labels[k] == v {
			delete(labels, k)
		}
	}
	set(body, "Labels", labels)
	set(body, "Image", ref)

	// A volume without a name would be replaced by an empty one.
	var binds []string
	var mounts []struct{ Target string }
	json.Unmarshal(old.HostConfig["Binds"], &binds)
	json.Unmarshal(old.HostConfig["Mounts"], &mounts)
	for _, m := range old.Mounts {
		known := slices.ContainsFunc(mounts, func(x struct{ Target string }) bool { return x.Target == m.Destination }) ||
			slices.ContainsFunc(binds, func(b string) bool {
				return strings.HasSuffix(b, ":"+m.Destination) || strings.Contains(b, ":"+m.Destination+":")
			})
		if m.Type == "volume" && !known {
			binds = append(binds, m.Name+":"+m.Destination)
		}
	}
	set(old.HostConfig, "Binds", binds)
	set(body, "HostConfig", old.HostConfig)

	var mode string
	json.Unmarshal(old.HostConfig["NetworkMode"], &mode)
	others = map[string]any{}
	for net, n := range old.Networks.Networks {
		if net == "bridge" || net == "host" || net == "none" {
			continue
		}
		end := map[string]any{"Aliases": slices.DeleteFunc(n.Aliases, func(a string) bool { return strings.HasPrefix(old.ID, a) }), "IPAMConfig": n.IPAMConfig}
		if net == mode {
			set(body, "NetworkingConfig", map[string]any{"EndpointsConfig": map[string]any{net: end}})
		} else {
			others[net] = end
		}
	}
	return body, others, nil
}
