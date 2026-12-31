package server

import (
	"encoding/xml"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeS3 keeps files in memory, like Cloudflare R2 would.
type fakeS3 struct {
	*httptest.Server
	mu    sync.Mutex
	files map[string][]byte
}

func newFakeS3() *fakeS3 {
	f := &fakeS3{files: map[string][]byte{}}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=k/") {
			http.Error(w, "no", 403)
			return
		}
		body, _ := io.ReadAll(r.Body)
		key := strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, "/box"), "/")
		f.mu.Lock()
		defer f.mu.Unlock()
		switch {
		case r.Method == "PUT":
			f.files[key] = body
		case r.Method == "DELETE":
			delete(f.files, key)
			w.WriteHeader(204)
		case key == "":
			type object struct {
				Key  string
				Size int
			}
			var out struct {
				XMLName  xml.Name `xml:"ListBucketResult"`
				Contents []object
			}
			for k, b := range f.files {
				if strings.HasPrefix(k, r.URL.Query().Get("prefix")) {
					out.Contents = append(out.Contents, object{k, len(b)})
				}
			}
			xml.NewEncoder(w).Encode(out)
		default:
			b, ok := f.files[key]
			if !ok {
				w.WriteHeader(404)
			}
			w.Write(b)
		}
	}))
	return f
}

func (f *fakeS3) names(prefix string) (out []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for k := range f.files {
		if strings.HasPrefix(k, prefix) {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return out
}

func TestRemoteStorage(t *testing.T) {
	t.Parallel()
	s := start(t, t.TempDir())
	boss := user(t, s, "boss", true)
	far := newFakeS3()
	defer far.Close()
	form := func(key, secret, endpoint string) int {
		code, _ := boss.post("/-/backups/storage", "endpoint", endpoint, "region", "auto", "bucket", "box", "prefix", "", "key", key, "secret", secret, "hour", "4", "keep", "1")
		return code
	}
	if code := form("wrong", "very-secret", far.URL); code != 400 {
		t.Fatal("a storage that refuses was saved", code)
	}
	if code := form("k", "very-secret", far.URL); code != 303 {
		t.Fatal(code)
	}
	if _, b := boss.get("/-/backups"); strings.Contains(b, "very-secret") || !strings.Contains(b, far.URL) {
		t.Error("the page shows the secret, or nothing")
	}
	if code := form("k", "", far.URL); code != 303 {
		t.Error("the saved secret was lost", code)
	}
	if code := form("k", "", "http://127.0.0.1:1"); code != 400 {
		t.Error("the secret was sent to another address", code)
	}
	for range 2 {
		if code, b := boss.post("/-/backups/now"); code != 303 {
			t.Fatal(code, b)
		}
		time.Sleep(1100 * time.Millisecond) // names have seconds
	}
	if got := far.names(""); len(got) != 1 {
		t.Errorf("the old copy is still there: %q", got)
	}
}

func TestAlerts(t *testing.T) {
	t.Parallel()
	s := start(t, t.TempDir())
	boss := user(t, s, "boss", true)
	got := make(chan string, 9)
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got <- string(b)
	}))
	defer hook.Close()
	if code, b := boss.post("/-/server/alerts", "address", hook.URL+"/token"); code != 303 {
		t.Fatal(code, b)
	}
	<-got
	s.notify("%s is down", "app / @everyone")
	if b := <-got; !strings.Contains(b, "app / @everyone is down") || !strings.Contains(b, `"parse":[]`) {
		t.Error(b)
	}
	if _, b := boss.get("/-/server"); strings.Contains(b, hook.URL) {
		t.Error("the page shows the address")
	}
}

func TestNewVersion(t *testing.T) {
	t.Parallel()
	for _, x := range []struct {
		a, b string
		want bool
	}{{"v0.10.0", "v0.9.9", true}, {"v0.3.0", "v0.3.0", false}, {"v0.2.0", "v0.3.0", false}, {"v1.0.0-rc1", "v0.3.0", false}, {"v9.0.0", "dev", false}} {
		if newer(x.a, x.b) != x.want {
			t.Error(x)
		}
	}
	asked := make(chan http.Header, 1)
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked <- r.Header
		io.WriteString(w, `{"tag_name":"v0.4.0","body":"**Good** <script>x</script>","html_url":"https://example.com/v0.4.0"}`)
	}))
	defer hub.Close()
	s := start(t, t.TempDir())
	s.Version, s.Releases = "v0.3.0", hub.URL
	boss, sam := user(t, s, "boss", true), user(t, s, "sam", false)
	s.checkNews(t.Context(), time.Now())
	if h := <-asked; h.Get("User-Agent") != "depozo" || h.Get("Referer") != "" {
		t.Error("the request says too much", h)
	}
	s.checkNews(t.Context(), time.Now()) // once a day: a second request would block here
	if _, b := boss.get("/-/server"); !strings.Contains(b, "New version v0.4.0") || !strings.Contains(b, "<strong>Good</strong>") || strings.Contains(b, "<script>x") {
		t.Error("the owner is not told")
	}
	if _, b := sam.get("/"); strings.Contains(b, "v0.4.0") {
		t.Error("everyone is told")
	}
	boss.post("/-/server/updates", "x", "x")
	if _, b := boss.get("/"); strings.Contains(b, "v0.4.0") {
		t.Error("still shown once off")
	}
}

func TestChart(t *testing.T) {
	t.Parallel()
	p, at := span{From: 0, To: 6000, Step: 60}, []int64{0, 60, 6000}
	c := newChart(chart{Unit: "percent"}, p, at, []series{{v: []float64{10, 30, 20}}})
	if s := c.Series[0]; s.Line != "M0.0 80.0h0L10.0 40.0M1000.0 60.0h0" || s.Area != "M0.0 80.0L10.0 40.0L10.0 100.0L0.0 100.0ZM1000.0 60.0L1000.0 100.0Z" || c.Top != "50.0 %" || c.High != "30.0 %" {
		t.Errorf("%+v", c)
	}
	c = newChart(chart{Unit: "percent", Stacked: true}, p, at, []series{{v: []float64{10, 30, 20}}, {v: []float64{10, 10, 20}}})
	if s := c.Series[1]; s.Line != "M0.0 60.0h0L10.0 20.0M1000.0 20.0h0" || c.High != "40.0 %" || s.Now != "20.0 %" {
		t.Errorf("stacked %+v", c)
	}
	if c := newChart(chart{Unit: "byte"}, p, at[:1], []series{{v: []float64{3 << 20}}}); c.Top != "5.0 MB" {
		t.Error("scale", c.Top)
	}
}

// TestMCP goes through the address, with a key: the same rights as its owner.
func TestMCP(t *testing.T) {
	t.Parallel()
	s := start(t, t.TempDir())
	boss := user(t, s, "boss", true)
	sam := user(t, s, "sam", false)
	boss.post("/new", "name", "private")
	call := func(p *person, tool, args string) string {
		r := httptest.NewRequest("POST", "/api/v1/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"`+tool+`","arguments":`+args+`}}`))
		r.Header.Set("Authorization", "Bearer "+p.key)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w.Body.String()
	}
	if b := call(boss, "list_repos", "{}"); !strings.Contains(b, "private") {
		t.Error(b)
	}
	if b := call(sam, "list_repos", "{}"); strings.Contains(b, "private") {
		t.Error("someone else sees it", b)
	}
	if b := call(sam, "server_state", "{}"); !strings.Contains(b, "isError") {
		t.Error("everyone reads the server", b)
	}
	if b := call(sam, "create_project", `{"name":"tool","repository":false}`); strings.Contains(b, "isError") {
		t.Error(b)
	}
	if r, err := s.DB.Repo("tool"); err != nil || r.Code {
		t.Error("project", r, err)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest("POST", "/api/v1/mcp", strings.NewReader("{}")))
	if w.Code != 401 {
		t.Error("no key", w.Code)
	}
}

func TestHome(t *testing.T) {
	t.Parallel()
	s := start(t, t.TempDir())
	boss, sam := user(t, s, "boss", true), user(t, s, "sam", false)
	boss.post("/new", "name", "old")
	if code, _ := sam.post("/old/edit", "name", "mine"); code != 404 {
		t.Error("renamed by a stranger", code)
	}
	if code, b := boss.post("/old/edit", "name", "new-name", "description", "About it"); code != 303 {
		t.Fatal(code, b)
	}
	if _, b := boss.get("/"); !strings.Contains(b, "new-name") || !strings.Contains(b, "About it") {
		t.Error("not renamed")
	}
	if code, _ := sam.post("/-/name", "name", "Hacked"); code != 403 {
		t.Error("name", code)
	}
	boss.post("/-/name", "name", "My <Corp>")
	for _, p := range []string{"/-/home", "/-/services", "/-/monitoring", "/-/schedules", "/-/backups", "/-/backups?with=r2", "/-/backups?with=s3", "/-/backups?with=save", "/-/server", "/-/mcp", "/account", "/members"} {
		if code, b := boss.get(p); code != 200 || !strings.Contains(b, "My &lt;Corp&gt;") {
			t.Error(p, code)
		}
	}
	if _, b := sam.get("/-/services"); strings.Contains(b, "new-name") {
		t.Error("a stranger sees the service")
	}
	if code, b := boss.post("/-/backups/first", "hour", "3", "keep", "7"); code != 303 {
		t.Error(code, b)
	}
	if _, b := boss.get("/-/backups"); strings.Contains(b, "/-/backups/first") {
		t.Error("the guide comes back")
	}
}
