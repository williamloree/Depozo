package ci

import (
	"strings"
	"testing"
)

func TestCompose(t *testing.T) {
	list, err := parseCompose(`
services:
  web:
    build: { context: app, args: { MODE: "${MODE:-fast}" } }
    ports: ["8080:3000/tcp"]
    environment: ["DB=postgres://${USER_NAME}@db", TOKEN]
    depends_on: { migrate: { condition: service_completed_successfully } }
    restart: always
  migrate:
    image: alpine
    command: sh -c "echo 'a b' && true"
    depends_on: [db]
  db:
    image: postgres:17
    volumes: ["data:/var/lib/postgresql/data/", "/cache"]
    healthcheck: { test: pg_isready, interval: 5s }
volumes: { data: }
`, map[string]string{"USER_NAME": "me", "TOKEN": "t"})
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 || list[0].Name != "db" || list[1].Name != "migrate" || !list[1].Job || list[2].Job {
		t.Fatalf("order: %+v", list)
	}
	web, db := list[2], list[0]
	if web.Port != 3000 || web.Env["DB"] != "postgres://me@db" || web.Env["TOKEN"] != "t" || web.Build.Args["MODE"] != "fast" || web.Build.File != "app/Dockerfile" {
		t.Errorf("web: %+v %+v", web, web.Build)
	}
	if c := list[1].Command; len(c) != 3 || c[2] != "echo 'a b' && true" {
		t.Errorf("command: %q", c)
	}
	if db.Volumes["/var/lib/postgresql/data"] != "data" || db.Volumes["/cache"] != "folder-cache" || db.Health["Interval"] != int64(5e9) {
		t.Errorf("db: %+v", db)
	}
}

// Whatever would reach the server itself must be refused.
func TestComposeRefuses(t *testing.T) {
	for _, line := range []string{
		"privileged: true", "network_mode: host", "pid: host", "cap_add: [SYS_ADMIN]", "devices: [/dev/sda]", "security_opt: [apparmor=unconfined]",
		"volumes: [/:/host]", "volumes: ['./x:/x']", "volumes: ['../x:/x']", "volumes: ['${HOME_DIR}:/x']", "volumes: ['~/x:/x']",
		"volumes: [{type: bind, source: /, target: /x}]", "volumes: [{source: /, target: /x}]", "volumes_from: [other]", "extends: {file: ../x.yml}",
		"build: ../other", "build: /etc", "build: {context: ., dockerfile: ../x}", "build: {context: ., network: host}", "build: {context: ., secrets: [x]}",
		"build: https://example.com/x.git", "image: '--privileged'", "ports: [{published: 80}]", "depends_on: [app]", "depends_on: [ghost]", "env_file: .env\n    ipc: host",
	} {
		if _, err := parseCompose("services:\n  app:\n    image: alpine\n    "+line+"\n", map[string]string{"HOME_DIR": "/"}); err == nil {
			t.Errorf("accepted: %s", line)
		}
	}
	for _, src := range []string{"", "services: {}", "services: {A B: {image: x}}", "services: {a: {image: x}}\nvolumes: {v: {driver_opts: {device: /}}}", "services: {a: {image: x}}\nvolumes: {v: {external: true}}", "services: {a: {image: x, command: '${X:?needed}'}}", "services: {a: }"} {
		if _, err := parseCompose(src, nil); err == nil {
			t.Errorf("accepted: %q", src)
		}
	}
}

func TestVars(t *testing.T) {
	v, err := ParseVars("# note\nA=1\nexport B = 'x y'\nC=\"l1\\nl2\"\nD=a=b\r\n\nE=")
	if err != nil || v["A"] != "1" || v["B"] != "x y" || v["C"] != "l1\nl2" || v["D"] != "a=b" || len(v) != 5 {
		t.Fatalf("%q %v", v, err)
	}
	if _, err := ParseVars("A=1\nnope"); err == nil || !strings.Contains(err.Error(), "line 2") {
		t.Fatal(err)
	}
}
