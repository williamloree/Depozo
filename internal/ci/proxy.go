package ci

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/williamloree/depozo/internal/auth"
	"github.com/williamloree/depozo/internal/store"
)

const proxyImage = "traefik:v3.6"

func (d *Deployer) name(suffix string) string { return "depozo-" + d.Label + "-" + suffix }
func (d *Deployer) secure() bool              { return d.Apps.Scheme == "https" }

// Address is where visitors find an environment.
func (d *Deployer) Address(e store.Env) string {
	if d.Apps == nil {
		return ""
	}
	if e.Domain != "" {
		return d.Apps.Scheme + "://" + e.Domain + d.port()
	}
	return d.Apps.Scheme + "://" + e.Host + "." + d.Apps.Host
}

func (d *Deployer) port() string {
	if p := d.Apps.Port(); p != "" {
		return ":" + p
	}
	return ""
}

// ProxyConfig is what Traefik asks for every two seconds.
func (d *Deployer) ProxyConfig() (any, error) {
	type m = map[string]any
	routers, services := m{}, m{}
	middles := m{"again": m{"retry": m{"attempts": 3, "initialInterval": "100ms"}}}
	// One router, so one certificate, per host: a wrong address must not break the others.
	route := func(name, h, middle string) {
		r := m{"rule": "Host(`" + h + "`)", "service": name, "entryPoints": []string{"web"}, "middlewares": []string{middle}} // every host was checked against a strict pattern
		if d.secure() {
			r["entryPoints"], r["tls"] = []string{"websecure"}, m{"certResolver": "le"}
		}
		routers[strings.ReplaceAll(h, ".", "-")+"-"+name] = r
	}
	add := func(name string, hosts, servers []string) {
		for _, h := range hosts {
			route(name, h, "again")
		}
		urls := make([]m, len(servers))
		for i, s := range servers {
			urls[i] = m{"url": s}
		}
		services[name] = m{"loadBalancer": m{"servers": urls}}
	}
	add("depozo", append([]string{d.Host}, d.Sites()...), []string{d.self()})
	envs, err := store.List(d.DB, store.ScanEnv, store.EnvQuery+"WHERE e.stopped = 0")
	if err != nil {
		return nil, err
	}
	live, err := store.List(d.DB, store.ScanDeploy, store.DeployQuery+"WHERE d.live = 1")
	if err != nil {
		return nil, err
	}
	domains, err := d.DB.Domains("")
	if err != nil {
		return nil, err
	}
	byEnv := map[int64]store.Deploy{}
	for _, l := range live {
		byEnv[l.EnvID] = l
	}
	for _, e := range envs {
		l, ok := byEnv[e.ID]
		if !ok {
			continue
		}
		hosts := []string{e.Host + "." + d.Apps.Hostname()}
		name := fmt.Sprint("e", e.ID)
		for _, x := range domains {
			if x.EnvID != e.ID {
				continue
			}
			if !x.Redirect {
				hosts = append(hosts, x.Host)
				continue
			}
			// Not permanent: browsers would remember it after the main address changes.
			middles["to-"+name] = m{"redirectRegex": m{"regex": "^https?://[^/]+/(.*)", "replacement": d.Address(e) + "/${1}"}}
			route(name, x.Host, "to-"+name)
		}
		var servers []string
		for i := range l.Replicas {
			servers = append(servers, fmt.Sprintf("http://%s:%d", d.container(e.ID, l.Service, l.ID, i), l.Port))
		}
		add(name, hosts, servers)
	}
	d.asked.Store(time.Now().UnixNano())
	return m{"http": m{"routers": routers, "services": services, "middlewares": middles}}, nil
}

// self is Depozo's own address, seen from Traefik.
func (d *Deployer) self() string {
	if d.inside {
		return "http://depozo:" + d.Port
	}
	return "http://host.docker.internal:" + d.Port
}

// settle waits until Traefik has read the new addresses.
func (d *Deployer) settle(ctx context.Context) {
	since := time.Now().UnixNano()
	for range 50 {
		if ctx.Err() != nil || d.asked.Load() > since {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	time.Sleep(1500 * time.Millisecond) // requests in progress and Traefik's own delay
}

// EnsureProxy starts Traefik, or replaces it when its settings changed.
func (d *Deployer) EnsureProxy(ctx context.Context) error {
	if err := d.Docker.Ping(ctx); err != nil {
		return fmt.Errorf("Docker is not reachable: start Depozo with -v %s:%s", Socket, Socket)
	}
	net := d.name("proxy")
	if err := d.network(ctx, net); err != nil {
		return err
	}
	// In a container, the host name is the container id.
	host, _ := os.Hostname()
	var me struct{ ID string }
	if d.Docker.call(ctx, "GET", "/containers/"+host+"/json", nil, &me) == nil && strings.HasPrefix(me.ID, host) {
		d.inside = true
		if err := d.join(ctx, net, me.ID, "depozo"); err != nil {
			return err
		}
	}
	port, ip := d.Apps.Port(), ""
	if strings.HasSuffix(d.Apps.Hostname(), "localhost") {
		ip = "127.0.0.1"
	}
	args := []string{
		"--providers.http.endpoint=" + d.self() + "/api/proxy", "--providers.http.pollInterval=2s", "--providers.http.pollTimeout=5s",
		"--providers.http.headers.Authorization=Bearer " + d.Token, "--providers.providersThrottleDuration=300ms",
		"--entryPoints.web.address=:80", "--entryPoints.web.transport.respondingTimeouts.readTimeout=0", // a long push is normal
		"--global.checkNewVersion=false", "--global.sendAnonymousUsage=false",
	}
	if port == "" {
		port = "80"
	}
	ports := map[string]any{"80/tcp": []any{map[string]string{"HostIp": ip, "HostPort": port}}}
	if d.secure() {
		args = append(args, "--entryPoints.web.http.redirections.entryPoint.to=websecure", "--entryPoints.web.http.redirections.entryPoint.scheme=https",
			"--entryPoints.websecure.address=:443", "--entryPoints.websecure.transport.respondingTimeouts.readTimeout=0", "--certificatesResolvers.le.acme.httpChallenge.entryPoint=web", "--certificatesResolvers.le.acme.storage=/acme/acme.json")
		ports = map[string]any{"80/tcp": []any{map[string]string{"HostPort": "80"}}, "443/tcp": []any{map[string]string{"HostPort": "443"}}}
	}
	body := map[string]any{
		"Image": proxyImage, "Cmd": args, "ExposedPorts": map[string]any{"80/tcp": map[string]any{}, "443/tcp": map[string]any{}},
		"HostConfig": map[string]any{
			"PortBindings": ports, "RestartPolicy": map[string]any{"Name": "unless-stopped"}, "Memory": int64(256 << 20),
			"SecurityOpt": []string{"no-new-privileges"}, "ExtraHosts": []string{"host.docker.internal:host-gateway"}, "LogConfig": logConfig,
			"Mounts": []any{map[string]any{"Type": "volume", "Source": d.name("acme"), "Target": "/acme"}}, "NetworkMode": net,
		},
	}
	b, _ := json.Marshal(body)
	hash := auth.Hash(string(b))
	body["Labels"] = map[string]string{"depozo.proxy": d.Label, "depozo.hash": hash}
	name := d.name("proxy")
	var now struct {
		State  struct{ Running bool }
		Config struct{ Labels map[string]string }
	}
	if d.Docker.call(ctx, "GET", "/containers/"+name+"/json", nil, &now) != nil || !now.State.Running || now.Config.Labels["depozo.hash"] != hash {
		if err := d.Docker.Pull(ctx, proxyImage); err != nil {
			return err
		}
		if err := d.Docker.Remove(ctx, name); err != nil && !isCode(err, 404) {
			return err
		}
		if err := d.Docker.call(ctx, "POST", "/containers/create?name="+name, body, nil); err != nil {
			return err
		}
		if err := d.Docker.call(ctx, "POST", "/containers/"+name+"/start", nil, nil); err != nil {
			d.Docker.Remove(ctx, name)
			return fmt.Errorf("Traefik cannot start: %w", err)
		}
	}
	envs, err := store.List(d.DB, store.ScanEnv, store.EnvQuery)
	if err != nil {
		return err
	}
	for _, e := range envs {
		if err := d.join(ctx, d.envNet(e.ID), name); err != nil && !isCode(err, 404) {
			slog.Warn("proxy network", "env", e.Name, "err", err)
		}
	}
	return nil
}

func (d *Deployer) envNet(env int64) string { return d.name(fmt.Sprint("e", env)) }

// shortcut: one Docker network per environment, about 30 fit Docker's default address pool; set default-address-pools beyond.
func (d *Deployer) network(ctx context.Context, name string) error {
	if d.Docker.call(ctx, "GET", "/networks/"+name, nil, nil) == nil {
		return nil
	}
	err := d.Docker.call(ctx, "POST", "/networks/create", map[string]any{"Name": name, "Labels": map[string]string{"depozo.app": d.Label}}, nil)
	if isCode(err, 409) {
		return nil
	}
	return err
}

// join does nothing when the container is already in the network.
func (d *Deployer) join(ctx context.Context, net, container string, aliases ...string) error {
	var n struct {
		Containers map[string]struct{ Name string }
	}
	if err := d.Docker.call(ctx, "GET", "/networks/"+net, nil, &n); err != nil {
		return err
	}
	for id, c := range n.Containers {
		if id == container || c.Name == container {
			return nil
		}
	}
	return d.Docker.call(ctx, "POST", "/networks/"+net+"/connect", map[string]any{"Container": container, "EndpointConfig": map[string]any{"Aliases": aliases}}, nil)
}

func (d *Deployer) ProxyName() string { return d.name("proxy") }

// RemoveProxy undoes EnsureProxy, for the tests.
func (d *Deployer) RemoveProxy(ctx context.Context) {
	host, _ := os.Hostname()
	d.Docker.Remove(ctx, d.name("proxy"))
	d.Docker.call(ctx, "POST", "/networks/"+d.name("proxy")+"/disconnect", map[string]any{"Container": host, "Force": true}, nil)
	d.Docker.call(ctx, "DELETE", "/networks/"+d.name("proxy"), nil, nil)
	d.Docker.call(ctx, "DELETE", "/volumes/"+d.name("acme"), nil, nil)
}

// Leftovers names what environments own in Docker, for the tests.
func (d *Deployer) Leftovers(ctx context.Context) ([]string, error) {
	cs, err := d.containers(ctx, 0)
	var out []string
	for _, c := range cs {
		out = append(out, c.name())
	}
	var vs struct{ Volumes []struct{ Name string } }
	err = errors.Join(err, d.Docker.call(ctx, "GET", "/volumes", nil, &vs))
	for _, v := range vs.Volumes {
		if strings.HasPrefix(v.Name, d.name("e")) {
			out = append(out, v.Name)
		}
	}
	var is []struct{ RepoTags []string }
	err = errors.Join(err, d.Docker.call(ctx, "GET", "/images/json", nil, &is))
	for _, i := range is {
		for _, t := range i.RepoTags {
			if strings.HasPrefix(t, "depozo-app/"+d.Label) {
				out = append(out, t)
			}
		}
	}
	return out, err
}

// SQL runs a query in the Postgres of an environment, for the tests.
func (d *Deployer) SQL(ctx context.Context, env int64, query string) (string, error) {
	var out strings.Builder
	code, err := d.Docker.Exec(ctx, d.dbName(env, "postgres"), &out, &out, "psql", "-U", "app", "-d", "app", "-At", "-v", "ON_ERROR_STOP=1", "-c", query)
	if err == nil && code != 0 {
		err = errors.New("psql failed")
	}
	return out.String(), err
}
