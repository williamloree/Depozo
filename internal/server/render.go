package server

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/alecthomas/chroma/v2"
	chtml "github.com/alecthomas/chroma/v2/formatters/html"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/alecthomas/chroma/v2/styles"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

//go:embed web
var web embed.FS

var french = func() map[string]string {
	m := map[string]string{}
	b, _ := web.ReadFile("web/fr.json")
	if err := json.Unmarshal(b, &m); err != nil {
		panic(err)
	}
	return m
}()

func lang(r *http.Request) string {
	first, _, _ := strings.Cut(r.Header.Get("Accept-Language"), ",")
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(first)), "fr") {
		return "fr"
	}
	return "en"
}

// tr translates an English source sentence; an unknown one stays in English.
func tr(lang, msg string, args ...any) string {
	if lang == "fr" {
		if f, ok := french[msg]; ok {
			msg = f
		}
	}
	if len(args) == 0 {
		return msg
	}
	return fmt.Sprintf(msg, args...)
}

var templates = func() map[string]*template.Template {
	out := map[string]*template.Template{}
	for _, l := range []string{"en", "fr"} {
		out[l] = template.Must(template.New("").Funcs(template.FuncMap{
			"t":    func(msg string, args ...any) string { return tr(l, msg, args...) },
			"lang": func() string { return l },
			"time": func(sec int64) template.HTML {
				d := time.Unix(sec, 0).UTC()
				return template.HTML(`<time datetime="` + d.Format(time.RFC3339) + `">` + d.Format("2006-01-02 15:04") + `</time>`)
			},
			"short": func(s string) string { return s[:min(7, len(s))] },
			"size":  func(n int64) string { return units(l, size(n)) },
			"units": func(v string) string { return units(l, v) },
			"path":  escapePath,
			"bare":  func(u string) string { return u[strings.Index(u, "://")+3:] },
			"join":  path.Join,
			"icon":  icon, "css": func() string { return cssURL }, "js": func() string { return jsURL }, "avatar": avatar, "crumbs": crumbs, "fid": fileID, "took": took, "stateIcon": stateIcon,
			"kindIcon": kindIcon, "kindName": kindName,
			"add": func(a, b int) int { return a + b },
			"env": func(tab string) string {
				e, ok := strings.CutPrefix(tab, "env:")
				if !ok {
					return ""
				}
				return e
			},
			"long": func(sec int64) string { return long(l, sec) },
			"has":  func(list []string, s string) bool { return slices.Contains(list, s) },
			"dict": func(kv ...any) map[string]any {
				m := map[string]any{}
				for i := 0; i+1 < len(kv); i += 2 {
					m[kv[i].(string)] = kv[i+1]
				}
				return m
			},
			"md": func(s string) template.HTML { return markdown(s, "", "") },
		}).ParseFS(web, "web/*.html"))
	}
	return out
}()

func escapePath(p string) string {
	parts := strings.Split(p, "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return strings.Join(parts, "/")
}

// long says for how long something has been running.
func long(lang string, sec int64) string {
	switch {
	case sec >= 86400:
		return tr(lang, "%d days", sec/86400)
	case sec >= 3600:
		return tr(lang, "%d hours", sec/3600)
	}
	return tr(lang, "%d minutes", sec/60)
}

var frenchUnits = strings.NewReplacer("GB", "Go", "MB", "Mo", "KB", "Ko", " B", " o", ".", ",")

// units writes a measure the way people of this language do.
func units(lang, v string) string {
	if lang == "fr" {
		return frenchUnits.Replace(v)
	}
	return v
}

func size(n int64) string {
	units := []string{"B", "KB", "MB", "GB"}
	f, i := float64(n), 0
	for f >= 1024 && i < len(units)-1 {
		f, i = f/1024, i+1
	}
	if i == 0 {
		return fmt.Sprintf("%d B", n)
	}
	return fmt.Sprintf("%.1f %s", f, units[i])
}

// linkKey carries where relative README links must point.
var linkKey = parser.NewContextKey()

type relative struct{}

func (relative) Transform(doc *ast.Document, _ text.Reader, pc parser.Context) {
	bases, ok := pc.Get(linkKey).([2]string)
	if !ok || bases[0] == "" {
		return
	}
	fix := func(dest []byte, base string) []byte {
		u, err := url.Parse(string(dest))
		if err != nil || u.IsAbs() || u.Host != "" || u.Path == "" || strings.HasPrefix(u.Path, "/") {
			return dest
		}
		u.Path = path.Join("/", u.Path)[1:]
		return []byte(base + u.String())
	}
	ast.Walk(doc, func(n ast.Node, enter bool) (ast.WalkStatus, error) {
		if enter {
			switch n := n.(type) {
			case *ast.Link:
				n.Destination = fix(n.Destination, bases[0])
			case *ast.Image:
				n.Destination = fix(n.Destination, bases[1])
			}
		}
		return ast.WalkContinue, nil
	})
}

// Raw HTML stays escaped: goldmark's unsafe mode is never enabled.
var md = goldmark.New(goldmark.WithExtensions(extension.GFM), goldmark.WithParserOptions(parser.WithASTTransformers(util.Prioritized(relative{}, 500))))

func markdown(src, links, images string) template.HTML {
	pc := parser.NewContext()
	pc.Set(linkKey, [2]string{links, images})
	var b bytes.Buffer
	if err := md.Convert([]byte(src), &b, parser.WithContext(pc)); err != nil {
		return template.HTML("<pre>" + template.HTMLEscapeString(src) + "</pre>")
	}
	return template.HTML(b.String())
}

var codeFormat = chtml.New(chtml.WithClasses(true), chtml.WithLineNumbers(true), chtml.WithLinkableLineNumbers(true, "L"), chtml.TabWidth(4))

func highlight(name, src string) template.HTML {
	lexer := lexers.Match(path.Base(name))
	if lexer == nil {
		lexer = lexers.Fallback
	}
	it, err := chroma.Coalesce(lexer).Tokenise(nil, src)
	if err != nil {
		return template.HTML("<pre>" + template.HTMLEscapeString(src) + "</pre>")
	}
	var b bytes.Buffer
	if err := codeFormat.Format(&b, styles.Get("github"), it); err != nil {
		return template.HTML("<pre>" + template.HTMLEscapeString(src) + "</pre>")
	}
	return template.HTML(b.String())
}

func static() http.Handler {
	var css bytes.Buffer
	for _, t := range [][2]string{{"light", "github"}, {"dark", "github-dark"}} {
		css.WriteString(":root[data-theme=" + t[0] + "] {\n")
		codeFormat.WriteCSS(&css, styles.Get(t[1]))
		css.WriteString("}\n")
	}
	css.WriteString(".bg, .chroma { background: none !important }\n")
	files, _ := fs.Sub(web, "web/static")
	h := http.StripPrefix("/static/", http.FileServerFS(files))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=3600")
		if r.PathValue("file") == "code.css" {
			w.Header().Set("Content-Type", "text/css")
			w.Write(css.Bytes())
			return
		}
		h.ServeHTTP(w, r)
	})
}
