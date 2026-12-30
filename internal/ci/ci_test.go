package ci

import (
	"bytes"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	c, err := Parse("steps:\n  - image: golang:1.26\n    run: go test ./...\n")
	if err != nil || c.Steps[0].Name != "golang:1.26" {
		t.Fatal(c, err)
	}
	c, err = Parse("steps:\n  - name: t\n    image: node:24\n    run: |\n      a\n      b\ndocker:\n  image: ghcr.io/me/app\npages: dist\ndeploy: true\n")
	if err != nil || c.Docker.File != "Dockerfile" || !c.Deploy || c.Steps[0].Run != "a\nb\n" {
		t.Fatal(c, err)
	}
	ok := "steps: [{image: a, run: b}]\n"
	for _, bad := range []string{"", "steps: []", "steps: [{image: a}]", "steps: [{run: a}]", "steps: [{image: '-v', run: a}]", ok + "typo: 1", ok + "pages: ../x", ok + "pages: /etc",
		ok + "docker: {image: 'x:1'}", ok + "docker: {image: '--x'}", ok + "docker: {image: x, file: ../../D}", "{{"} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("%q must be refused", bad)
		}
	}
	_, err = Parse("steps:\n  - image: a\n    run: b\n    oops: 1\n")
	if err == nil || !strings.Contains(err.Error(), "4") {
		t.Fatal("the faulty line must be shown:", err)
	}
}

func TestMask(t *testing.T) {
	var b bytes.Buffer
	m := newMask(&b, []string{"hunter2", "line-one\nline-two", "ab"}, 200)
	for _, p := range []string{"x hun", "ter2 y\nline", "-two ab\n", "tail hunter2"} {
		m.Write([]byte(p))
	}
	m.Flush()
	if b.String() != "x *** y\n*** ab\ntail ***" {
		t.Fatalf("%q", b.String())
	}
	m.Write([]byte(strings.Repeat("z", 500) + "\n"))
	m.Write([]byte("more\n"))
	if !strings.HasSuffix(b.String(), "[log truncated]\n") {
		t.Fatal("limit ignored")
	}
}

func TestSecretNames(t *testing.T) {
	for n, want := range map[string]bool{"NPM_TOKEN": true, "PATH": false, "DEPOZO_SHA": false, "LD_PRELOAD": false, "a": false, "A=B": false} {
		if ValidSecret(n) != want {
			t.Error(n)
		}
	}
}
