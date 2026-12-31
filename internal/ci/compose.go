package ci

import (
	"errors"
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/goccy/go-yaml"
)

// service is one container of an environment, whatever file it comes from.
type service struct {
	Name       string
	Image      string // to pull; empty when Build is set
	Build      *build
	Command    []string
	Entrypoint []string
	Env        map[string]string
	Volumes    map[string]string // folder in the container -> volume name
	ReadOnly   map[string]bool   // the same folders
	Port       int
	Needs      []string
	Health     map[string]any // as the Docker API wants it
	User, Dir  string
	Job        bool // others wait for its end
}

type build struct {
	Context, File, Target string
	Args                  map[string]string
}

var serviceRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,24}$`)
var volumeRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,60}$`)
var varRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)

// These keys change nothing here: Depozo already decides names, networks and restarts.
var skippedKeys = []string{"restart", "container_name", "networks", "labels", "init", "hostname", "stop_grace_period", "pull_policy", "logging", "platform"}

// parseCompose reads the safe part of a compose file. Running "docker compose" on it instead
// would let a repository mount the server's disk, so an unknown key is an error.
func parseCompose(src string, vars map[string]string) ([]service, error) {
	var doc struct {
		Services map[string]map[string]any `yaml:"services"`
		Volumes  map[string]map[string]any `yaml:"volumes"`
	}
	if err := yaml.Unmarshal([]byte(src), &doc); err != nil {
		return nil, errors.New(yaml.FormatError(err, false, true))
	}
	if len(doc.Services) == 0 || len(doc.Services) > 20 {
		return nil, errors.New("services: between 1 and 20 services are needed")
	}
	for name, v := range doc.Volumes {
		for k := range v {
			if k == "external" || k == "driver_opts" {
				return nil, fmt.Errorf("volumes.%s: %q is not allowed", name, k)
			}
		}
	}
	found := map[string]service{}
	jobs := map[string]bool{}
	for name, raw := range doc.Services {
		if !serviceRe.MatchString(name) {
			return nil, fmt.Errorf("services: the name %q must use at most 25 small letters, digits, - and _", name)
		}
		x, err := expand(raw, vars)
		if err != nil {
			return nil, fmt.Errorf("service %s: %w", name, err)
		}
		s, err := readService(name, x.(map[string]any), vars, jobs)
		if err != nil {
			return nil, fmt.Errorf("service %s: %w", name, err)
		}
		found[name] = s
	}
	var out []service
	state := map[string]int{}
	var visit func(string) error
	visit = func(n string) error {
		s, ok := found[n]
		switch {
		case !ok:
			return fmt.Errorf("depends_on: there is no service %q", n)
		case state[n] == 1:
			return fmt.Errorf("depends_on: %s waits for itself", n)
		case state[n] == 2:
			return nil
		}
		state[n] = 1
		for _, d := range s.Needs {
			if err := visit(d); err != nil {
				return err
			}
		}
		state[n] = 2
		s.Job = jobs[n]
		out = append(out, s)
		return nil
	}
	for _, n := range slices.Sorted(maps.Keys(found)) {
		if err := visit(n); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func readService(name string, raw map[string]any, vars map[string]string, jobs map[string]bool) (service, error) {
	s := service{Name: name, Env: map[string]string{}, Volumes: map[string]string{}, ReadOnly: map[string]bool{}}
	bad := func(key string) error { return fmt.Errorf("%s: this form is not understood", key) }
	if _, ok := raw["env_file"]; ok { // the file is not in the repository: the environment's variables replace it
		maps.Copy(s.Env, vars)
	}
	for _, key := range slices.Sorted(maps.Keys(raw)) {
		v := raw[key]
		var ok bool
		switch key {
		case "env_file":
		case "image":
			if s.Image, ok = v.(string); !ok || !imageRe.MatchString(s.Image) {
				return s, errors.New("image: the name is not valid")
			}
		case "build":
			s.Build = &build{Context: ".", Args: map[string]string{}}
			if c, ok := v.(string); ok {
				s.Build.Context = c
			} else if m, ok := v.(map[string]any); ok {
				for k, v := range m {
					switch k {
					case "context":
						s.Build.Context = text(v)
					case "dockerfile":
						s.Build.File = text(v)
					case "target":
						s.Build.Target = text(v)
					case "args":
						if !pairs(v, vars, s.Build.Args) {
							return s, bad("build.args")
						}
					default:
						return s, fmt.Errorf("build.%s is not supported", k)
					}
				}
			} else {
				return s, bad(key)
			}
			if s.Build.File == "" {
				s.Build.File = "Dockerfile"
			}
			if strings.Contains(s.Build.Context, "://") || !inside(s.Build.Context) || !inside(s.Build.File) || (s.Build.Target != "" && !volumeRe.MatchString(s.Build.Target)) {
				return s, errors.New("build: must stay inside the repository")
			}
			s.Build.File = path.Join(s.Build.Context, s.Build.File)
		case "command", "entrypoint":
			var list []string
			if c, isText := v.(string); isText {
				if list, ok = words(c); !ok {
					return s, bad(key)
				}
			} else if list, ok = texts(v); !ok {
				return s, bad(key)
			}
			if key == "command" {
				s.Command = list
			} else {
				s.Entrypoint = list
			}
		case "environment":
			if !pairs(v, vars, s.Env) {
				return s, bad(key)
			}
		case "ports", "expose":
			list, ok := v.([]any)
			if !ok {
				return s, bad(key)
			}
			for i, p := range list {
				t := text(p)
				if m, ok := p.(map[string]any); ok {
					t = text(m["target"])
				}
				t, _, _ = strings.Cut(t[strings.LastIndex(t, ":")+1:], "/")
				n, err := strconv.Atoi(t)
				if err != nil || n < 1 || n > 65535 {
					return s, bad(key)
				}
				if s.Port == 0 || key == "ports" && i == 0 {
					s.Port = n
				}
			}
		case "volumes":
			list, ok := v.([]any)
			if !ok {
				return s, bad(key)
			}
			for _, x := range list {
				var from, to string
				var ro bool
				if m, ok := x.(map[string]any); ok {
					from, to = text(m["source"]), text(m["target"])
					ro = m["read_only"] == true
					if m["type"] != "volume" {
						return s, errors.New("volumes: only named volumes are allowed")
					}
				} else if p := strings.Split(text(x), ":"); len(p) == 1 {
					to = p[0]
				} else {
					from, to = p[0], p[1]
					ro = len(p) > 2 && p[2] == "ro"
				}
				if from == "" {
					from = folderVolume(to)
				}
				if !volumeRe.MatchString(from) {
					return s, fmt.Errorf("volumes: %q is a folder of the server, use a named volume or copy the files in the image", from)
				}
				if !path.IsAbs(to) {
					return s, bad(key)
				}
				s.Volumes[path.Clean(to)] = from
				s.ReadOnly[path.Clean(to)] = ro
			}
		case "depends_on":
			if m, ok := v.(map[string]any); ok {
				s.Needs = slices.Sorted(maps.Keys(m))
				for n, c := range m {
					if c, _ := c.(map[string]any); c["condition"] == "service_completed_successfully" {
						jobs[n] = true
					}
				}
			} else if s.Needs, ok = texts(v); !ok {
				return s, bad(key)
			}
		case "healthcheck":
			m, ok := v.(map[string]any)
			if !ok {
				return s, bad(key)
			}
			if m["disable"] == true {
				s.Health = map[string]any{"Test": []string{"NONE"}}
				continue
			}
			s.Health = map[string]any{}
			for k, v := range m {
				switch k {
				case "test":
					list, ok := texts(v)
					if t, isText := v.(string); isText {
						list, ok = []string{"CMD-SHELL", t}, true
					}
					if !ok {
						return s, bad("healthcheck.test")
					}
					s.Health["Test"] = list
				case "retries":
					n, _ := strconv.Atoi(text(v))
					s.Health["Retries"] = n
				case "interval", "timeout", "start_period", "start_interval":
					d, err := time.ParseDuration(text(v))
					if err != nil {
						return s, bad("healthcheck." + k)
					}
					s.Health[map[string]string{"interval": "Interval", "timeout": "Timeout", "start_period": "StartPeriod", "start_interval": "StartInterval"}[k]] = int64(d)
				}
			}
		case "user":
			s.User = text(v)
		case "working_dir":
			s.Dir = text(v)
		default:
			if !slices.Contains(skippedKeys, key) {
				return s, fmt.Errorf("%q is not supported", key)
			}
		}
	}
	if s.Image == "" && s.Build == nil {
		return s, errors.New("image or build is missing")
	}
	if s.Build != nil {
		s.Image = ""
	}
	return s, nil
}

// words cuts a command like compose does: at spaces, quotes keep them, no shell.
func words(s string) (out []string, ok bool) {
	var b strings.Builder
	var quote rune
	started, escaped := false, false
	for _, r := range s {
		switch {
		case escaped:
			b.WriteRune(r)
			escaped = false
		case r == '\\' && quote != '\'':
			started, escaped = true, true
		case quote != 0 && r == quote:
			quote = 0
		case quote == 0 && (r == '"' || r == '\''):
			quote, started = r, true
		case quote == 0 && strings.ContainsRune(" \t\n", r):
			if started {
				out = append(out, b.String())
				b.Reset()
				started = false
			}
		default:
			b.WriteRune(r)
			started = true
		}
	}
	if started {
		out = append(out, b.String())
	}
	return out, quote == 0 && !escaped
}

func folderVolume(p string) string {
	return "folder-" + strings.Trim(regexp.MustCompile(`[^a-zA-Z0-9]+`).ReplaceAllString(p, "-"), "-")
}

func text(v any) string {
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}

func texts(v any) ([]string, bool) {
	list, ok := v.([]any)
	out := make([]string, len(list))
	for i, x := range list {
		out[i] = text(x)
	}
	return out, ok
}

// pairs reads NAME: value or - NAME=value; a name alone takes the environment's variable.
func pairs(v any, vars, into map[string]string) bool {
	add := func(k, val string, has bool) bool {
		if !varRe.MatchString(k) {
			return false
		}
		if has {
			into[k] = val
		} else if val, ok := vars[k]; ok {
			into[k] = val
		}
		return true
	}
	if m, ok := v.(map[string]any); ok {
		for k, x := range m {
			if !add(k, text(x), x != nil) {
				return false
			}
		}
		return true
	}
	list, ok := texts(v)
	for _, l := range list {
		k, val, has := strings.Cut(l, "=")
		if !add(k, val, has) {
			return false
		}
	}
	return ok
}

var expandRe = regexp.MustCompile(`\$(?:\$|([A-Za-z_][A-Za-z0-9_]*)|\{([A-Za-z_][A-Za-z0-9_]*)(?:(:?[-?])([^}]*))?\}|)`)

// expand replaces ${NAME}, ${NAME:-default} and ${NAME:?message} in every text.
func expand(v any, vars map[string]string) (any, error) {
	switch v := v.(type) {
	case string:
		var err error
		out := expandRe.ReplaceAllStringFunc(v, func(m string) string {
			g := expandRe.FindStringSubmatch(m)
			name := g[1] + g[2]
			if m == "$$" {
				return "$"
			}
			if name == "" {
				err = fmt.Errorf("%q: write $$ for a dollar sign", v)
				return ""
			}
			val, ok := vars[name]
			if strings.HasPrefix(g[3], ":") {
				ok = val != ""
			}
			if ok || g[3] == "" {
				return val
			}
			if strings.HasSuffix(g[3], "?") {
				err = fmt.Errorf("the variable %s is missing: %s", name, g[4])
			}
			return g[4]
		})
		return out, err
	case []any:
		out := make([]any, len(v))
		for i := range v {
			var err error
			if out[i], err = expand(v[i], vars); err != nil {
				return nil, err
			}
		}
		return out, nil
	case map[string]any:
		out := map[string]any{}
		for k := range v {
			var err error
			if out[k], err = expand(v[k], vars); err != nil {
				return nil, err
			}
		}
		return out, nil
	}
	return v, nil
}

// ParseVars reads the NAME=value lines of a .env text.
func ParseVars(src string) (map[string]string, error) {
	vars := map[string]string{}
	n := 0
	for l := range strings.Lines(src) {
		n++
		l = strings.TrimSpace(l)
		if l == "" || l[0] == '#' {
			continue
		}
		k, v, ok := strings.Cut(strings.TrimPrefix(l, "export "), "=")
		if k = strings.TrimSpace(k); !ok || !varRe.MatchString(k) {
			return nil, fmt.Errorf("line %d: write NAME=value", n)
		}
		v = strings.TrimSpace(v)
		if len(v) > 1 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
			quote := v[0]
			v = v[1 : len(v)-1]
			if quote == '"' {
				v = strings.ReplaceAll(v, `\n`, "\n")
			}
		}
		vars[k] = v
	}
	return vars, nil
}
