package gitx

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"strings"

	"github.com/williamloree/depozo/internal/netguard"
)

var ErrImport = errors.New("import failed: check the address and the token (a private or renamed repository answers this way)")

// localImport lets tests import from a loopback server.
var localImport = false

// Import copies branches and tags; the token travels in the environment only.
func (r Repo) Import(ctx context.Context, address, token string) (branch string, err error) {
	u, err := url.Parse(address)
	if err != nil || u.Host == "" || u.User != nil || (u.Scheme != "https" && !localImport) {
		return "", errors.New("the address must look like https://github.com/me/project.git")
	}
	ip := netip.MustParseAddr("127.0.0.1")
	if !localImport {
		if ip, err = netguard.Resolve(ctx, u.Hostname()); err != nil {
			return "", err
		}
	}
	port := u.Port()
	if port == "" {
		port = "443"
	}
	pin := ip.String()
	if ip.Is6() {
		pin = "[" + pin + "]"
	}
	conf := [][2]string{
		{"protocol.allow", "never"}, {"protocol." + u.Scheme + ".allow", "always"},
		{"http.followRedirects", "false"}, {"http.proxy", ""}, {"credential.helper", ""},
		{"http.curloptResolve", u.Hostname() + ":" + port + ":" + pin},
	}
	if token != "" {
		conf = append(conf, [2]string{"http.extraHeader", "Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:"+token))})
	}
	git := func(args ...string) (string, error) {
		c := r.Command(ctx, args...)
		c.Env = append(c.Env, fmt.Sprintf("GIT_CONFIG_COUNT=%d", len(conf)))
		for i, kv := range conf {
			c.Env = append(c.Env, fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", i, kv[0]), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", i, kv[1]))
		}
		out, err := c.Output()
		return string(out), err
	}
	head, err := git("ls-remote", "--symref", "--", u.String(), "HEAD")
	if err != nil {
		return "", ErrImport
	}
	if _, err := git("fetch", "--quiet", "--no-write-fetch-head", "--", u.String(), "+refs/heads/*:refs/heads/*", "+refs/tags/*:refs/tags/*"); err != nil {
		return "", ErrImport
	}
	branch = "main"
	if name, ok := strings.CutPrefix(head, "ref: refs/heads/"); ok {
		branch, _, _ = strings.Cut(name, "\t")
	}
	return branch, r.SetHead(ctx, branch)
}
