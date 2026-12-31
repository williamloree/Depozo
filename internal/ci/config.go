// Package ci runs what repositories hold in Docker containers: CI steps and environments.
package ci

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"

	"github.com/goccy/go-yaml"
)

const File = ".depozo.yml"

type Step struct {
	Name  string `yaml:"name"`
	Image string `yaml:"image"`
	Run   string `yaml:"run"`
}

type Config struct {
	Steps  []Step `yaml:"steps"`
	Docker *struct {
		Image string `yaml:"image"`
		File  string `yaml:"file"`
	} `yaml:"docker"`
	Pages  string `yaml:"pages"`
	Deploy bool   `yaml:"deploy"`
}

var imageRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._/:@-]{0,254}$`)
var targetRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._/:-]{0,200}$`)

func Parse(src string) (Config, error) {
	var c Config
	if err := yaml.UnmarshalWithOptions([]byte(src), &c, yaml.Strict()); err != nil {
		return c, errors.New(yaml.FormatError(err, false, true))
	}
	if len(c.Steps) == 0 || len(c.Steps) > 50 {
		return c, errors.New("steps: between 1 and 50 steps are needed")
	}
	for i := range c.Steps {
		s := &c.Steps[i]
		if !imageRe.MatchString(s.Image) {
			return c, fmt.Errorf("step %d: image is missing or invalid", i+1)
		}
		if strings.TrimSpace(s.Run) == "" {
			return c, fmt.Errorf("step %d: run is missing", i+1)
		}
		if s.Name == "" {
			s.Name = s.Image
		}
	}
	if d := c.Docker; d != nil {
		name := d.Image[strings.LastIndex(d.Image, "/")+1:]
		if !targetRe.MatchString(d.Image) || strings.Contains(name, ":") {
			return c, errors.New("docker.image: give a name without a tag, like ghcr.io/me/app")
		}
		if d.File == "" {
			d.File = "Dockerfile"
		}
		if !inside(d.File) {
			return c, errors.New("docker.file: must stay inside the repository")
		}
	}
	if c.Pages != "" && !inside(c.Pages) {
		return c, errors.New("pages: must be a folder of the repository")
	}
	return c, nil
}

func inside(p string) bool {
	c := path.Clean(p)
	return !path.IsAbs(p) && c != ".." && !strings.HasPrefix(c, "../") && !strings.HasPrefix(p, "-") && !strings.ContainsAny(p, "\\\n\x00")
}
