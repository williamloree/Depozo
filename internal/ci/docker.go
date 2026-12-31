package ci

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
)

const Socket = "/var/run/docker.sock"

// Docker is the small part of the Docker Engine API that CI and environments need.
type Docker struct {
	Base string
	HTTP *http.Client
}

func NewDocker() *Docker {
	return &Docker{"http://docker", &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", Socket)
	}}}}
}

type apiError struct {
	Code int
	Msg  string
}

func (e *apiError) Error() string { return "docker: " + e.Msg }

func isCode(err error, code int) bool {
	var e *apiError
	return errors.As(err, &e) && e.Code == code
}

func (d *Docker) do(ctx context.Context, method, path string, body io.Reader, ctype string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, method, d.Base+path, body)
	if err != nil {
		return nil, err
	}
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	res, err := d.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode >= 400 {
		defer res.Body.Close()
		var m struct{ Message string }
		b, _ := io.ReadAll(io.LimitReader(res.Body, 1<<16))
		if json.Unmarshal(b, &m) != nil || m.Message == "" {
			m.Message = res.Status
		}
		return nil, &apiError{res.StatusCode, m.Message}
	}
	return res.Body, nil
}

func (d *Docker) call(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	ctype := ""
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body, ctype = bytes.NewReader(b), "application/json"
	}
	res, err := d.do(ctx, method, path, body, ctype)
	if err != nil {
		return err
	}
	defer res.Close()
	if out != nil {
		return json.NewDecoder(res).Decode(out)
	}
	_, err = io.Copy(io.Discard, res)
	return err
}

func (d *Docker) Ping(ctx context.Context) error { return d.call(ctx, "GET", "/version", nil, nil) }

// Pull refreshes an image, and falls back on the local copy when the registry is unreachable.
func (d *Docker) Pull(ctx context.Context, image string) error {
	if !strings.Contains(image, "@") && !strings.Contains(image[strings.LastIndex(image, "/")+1:], ":") {
		image += ":latest"
	}
	res, err := d.do(ctx, "POST", "/images/create?fromImage="+url.QueryEscape(image), nil, "")
	if err == nil {
		defer res.Close()
		for dec := json.NewDecoder(res); ; {
			var m struct{ Error string }
			if e := dec.Decode(&m); e != nil {
				if e != io.EOF {
					err = e
				}
				break
			}
			if m.Error != "" {
				err = errors.New(m.Error)
			}
		}
	}
	if err != nil && ctx.Err() == nil && d.call(ctx, "GET", "/images/"+image+"/json", nil, nil) == nil {
		return nil
	}
	return err
}

const network = "depozo-ci"

func (d *Docker) EnsureNetwork(ctx context.Context) error {
	if d.call(ctx, "GET", "/networks/"+network, nil, nil) == nil {
		return nil
	}
	err := d.call(ctx, "POST", "/networks/create", map[string]any{"Name": network}, nil)
	if isCode(err, 409) {
		return nil
	}
	return err
}

type container struct {
	Image, Label, Volume string
	Script               string
	Env                  []string
	Args                 []string // the script's "$@"
	Socket               bool     // only for Depozo's own fixed build command, never for a step
}

func (d *Docker) Create(ctx context.Context, c container) (string, error) {
	mount := map[string]any{"Type": "volume", "Source": c.Volume, "Target": "/work", "ReadOnly": c.Socket}
	host := map[string]any{
		"Mounts": []any{mount}, "NetworkMode": network, "Memory": int64(2 << 30), "MemorySwap": int64(2 << 30), "PidsLimit": 2048,
		"SecurityOpt": []string{"no-new-privileges"}, "CapDrop": []string{"NET_RAW", "MKNOD", "AUDIT_WRITE"}, "Init": true,
		"LogConfig": map[string]any{"Type": "json-file", "Config": map[string]string{"max-size": "20m", "max-file": "1"}},
	}
	if c.Socket {
		host["Binds"] = []string{Socket + ":" + Socket}
	}
	var out struct{ ID string }
	err := d.call(ctx, "POST", "/containers/create", map[string]any{
		"Image": c.Image, "Entrypoint": []string{"sh", "-ec"}, "Cmd": append([]string{c.Script, "sh"}, c.Args...), "Env": c.Env, "User": "0:0",
		"WorkingDir": "/work", "Labels": map[string]string{"depozo": c.Label}, "HostConfig": host,
	}, &out)
	return out.ID, err
}

func (d *Docker) CopyIn(ctx context.Context, id, dir string, tar io.Reader) error {
	res, err := d.do(ctx, "PUT", "/containers/"+id+"/archive?path="+url.QueryEscape(dir), tar, "application/x-tar")
	if err != nil {
		return err
	}
	return res.Close()
}

func (d *Docker) CopyOut(ctx context.Context, id, path string) (io.ReadCloser, error) {
	return d.do(ctx, "GET", "/containers/"+id+"/archive?path="+url.QueryEscape(path), nil, "")
}

// Run starts a container, copies its output to w and returns its exit code.
func (d *Docker) Run(ctx context.Context, id string, w io.Writer) (int, error) {
	if err := d.call(ctx, "POST", "/containers/"+id+"/start", nil, nil); err != nil {
		return 0, err
	}
	logs, err := d.do(ctx, "GET", "/containers/"+id+"/logs?follow=1&stdout=1&stderr=1", nil, "")
	if err != nil {
		return 0, err
	}
	defer logs.Close()
	if err := split(logs, w, w); err != nil {
		return 0, err
	}
	var out struct{ StatusCode int }
	err = d.call(ctx, "POST", "/containers/"+id+"/wait", nil, &out)
	return out.StatusCode, err
}

// split separates the two outputs that Docker sends in one stream.
func split(r io.Reader, stdout, stderr io.Writer) error {
	for {
		var head [8]byte
		if _, err := io.ReadFull(r, head[:]); err == io.EOF {
			return nil
		} else if err != nil {
			return err
		}
		w := stdout
		if head[0] == 2 {
			w = stderr
		}
		if _, err := io.CopyN(w, r, int64(binary.BigEndian.Uint32(head[4:]))); err != nil {
			return err
		}
	}
}

// Exec runs a command in a running container and returns its exit code.
func (d *Docker) Exec(ctx context.Context, id string, stdout, stderr io.Writer, cmd ...string) (int, error) {
	var ex struct{ ID string }
	if err := d.call(ctx, "POST", "/containers/"+id+"/exec", map[string]any{"AttachStdout": true, "AttachStderr": true, "Cmd": cmd}, &ex); err != nil {
		return 0, err
	}
	out, err := d.do(ctx, "POST", "/exec/"+ex.ID+"/start", strings.NewReader(`{"Detach":false,"Tty":false}`), "application/json")
	if err != nil {
		return 0, err
	}
	defer out.Close()
	if err := split(out, stdout, stderr); err != nil {
		return 0, err
	}
	var st struct{ ExitCode int }
	err = d.call(ctx, "GET", "/exec/"+ex.ID+"/json", nil, &st)
	return st.ExitCode, err
}

func (d *Docker) Remove(ctx context.Context, id string) error {
	return d.call(ctx, "DELETE", "/containers/"+id+"?force=1&v=1", nil, nil)
}

func (d *Docker) CreateVolume(ctx context.Context, name, label string) error {
	return d.call(ctx, "POST", "/volumes/create", map[string]any{"Name": name, "Labels": map[string]string{"depozo": label}}, nil)
}

// Clean removes every container and volume that carries our label.
func (d *Docker) Clean(ctx context.Context, label string) error {
	f, _ := json.Marshal(map[string][]string{"label": {"depozo=" + label}})
	q := url.QueryEscape(string(f))
	var cs []struct{ ID string }
	if err := d.call(ctx, "GET", "/containers/json?all=1&filters="+q, nil, &cs); err != nil {
		return err
	}
	for _, c := range cs {
		if err := d.Remove(ctx, c.ID); err != nil && !isCode(err, 404) && !isCode(err, 409) {
			return err
		}
	}
	var vs struct{ Volumes []struct{ Name string } }
	if err := d.call(ctx, "GET", "/volumes?filters="+q, nil, &vs); err != nil {
		return err
	}
	for _, v := range vs.Volumes {
		if err := d.call(ctx, "DELETE", "/volumes/"+v.Name+"?force=1", nil, nil); err != nil {
			return fmt.Errorf("volume %s: %w", v.Name, err)
		}
	}
	return nil
}
