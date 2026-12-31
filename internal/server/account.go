package server

import (
	"database/sql"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/williamloree/depozo/internal/auth"
	"github.com/williamloree/depozo/internal/store"
)

const sessionLife = 30 * 24 * time.Hour

func (s *Server) webRoutes() []route {
	return []route{
		{"GET /{$}", member, false, s.home},
		{"GET /login", public, false, func(c *Ctx) error { return s.ok(c, "login.html", "Sign in", map[string]any{"Next": c.Form("next")}) }},
		{"POST /login", public, false, s.login},
		{"POST /logout", member, false, s.logout},
		{"GET /setup", public, false, s.setupPage},
		{"POST /setup", public, false, s.setupOwner},
		{"GET /invite/{key}", public, false, s.invitePage},
		{"POST /invite/{key}", public, false, s.join},
		{"GET /account", member, false, func(c *Ctx) error { return s.accountPage(c, "") }},
		{"POST /account/preview", member, false, preview},
		{"POST /account/keys", member, false, s.addKey},
		{"POST /account/keys/{id}/delete", member, false, s.deleteKey},
		{"POST /account/password", member, false, s.changePassword},
		{"GET /members", owner, false, func(c *Ctx) error { return s.membersPage(c, "") }},
		{"POST /members/invite", owner, false, s.invite},
		{"POST /members/{id}/remove", owner, false, s.removeMember},
		{"GET /new", member, false, s.newPage},
		{"POST /new", member, false, s.newRepo},
		{"POST /new/app", owner, false, s.newApp},
		{"POST /import", member, false, s.importRepo},
	}
}

func (s *Server) cookie() string {
	if s.base.Scheme == "https" {
		return "__Host-depozo"
	}
	return "depozo"
}

func (s *Server) sessionUser(r *http.Request) *store.User {
	ck, err := r.Cookie(s.cookie())
	if err != nil {
		return nil
	}
	u, err := store.ScanUser(s.DB.QueryRow("SELECT "+store.UserCols+" FROM sessions s JOIN users u ON u.id = s.user_id WHERE s.hash = ? AND s.expires_at > ? AND u.disabled_at IS NULL", auth.Hash(ck.Value), store.Now()))
	if err != nil {
		return nil
	}
	return &u
}

func (s *Server) keyUser(key string) *store.User {
	if key == "" {
		return nil
	}
	h := auth.Hash(key)
	u, err := store.ScanUser(s.DB.QueryRow("SELECT "+store.UserCols+" FROM tokens t JOIN users u ON u.id = t.user_id WHERE t.hash = ? AND u.disabled_at IS NULL", h))
	if err != nil {
		return nil
	}
	s.DB.Exec("UPDATE tokens SET used_at = ? WHERE hash = ? AND COALESCE(used_at, 0) < ?", store.Now(), h, store.Now()-600)
	return &u
}

func (s *Server) openSession(c *Ctx, user int64) error {
	key := auth.NewKey("")
	s.DB.Exec("DELETE FROM sessions WHERE expires_at < ?", store.Now())
	if _, err := s.DB.Exec("INSERT INTO sessions(hash, user_id, expires_at) VALUES (?,?,?)", auth.Hash(key), user, time.Now().Add(sessionLife).Unix()); err != nil {
		return err
	}
	s.setCookie(c, key, int(sessionLife.Seconds()))
	return nil
}

func (s *Server) setCookie(c *Ctx, v string, age int) {
	http.SetCookie(c.W, &http.Cookie{Name: s.cookie(), Value: v, Path: "/", MaxAge: age, HttpOnly: true, Secure: s.base.Scheme == "https", SameSite: http.SameSiteLaxMode})
}

// checkLogin limits guesses per address, and more loosely per name so that a stranger cannot lock someone out quickly.
func (s *Server) checkLogin(r *http.Request, name, password string) (int64, error) {
	ip, who := "ip "+s.clientIP(r), "name "+strings.ToLower(name)
	if s.tries.add(ip, 0) >= 10 || s.tries.add(who, 0) >= 60 {
		return 0, fail(429, "Too many attempts, wait 15 minutes")
	}
	var id int64
	var hash string
	s.DB.QueryRow("SELECT id, password FROM users WHERE name = ? AND disabled_at IS NULL", name).Scan(&id, &hash)
	if len(password) > 1000 || !auth.CheckPassword(hash, password) {
		s.tries.add(ip, 1)
		s.tries.add(who, 1)
		return 0, fail(401, "Wrong name or password")
	}
	return id, nil
}

func (s *Server) login(c *Ctx) error {
	id, err := s.checkLogin(c.R, c.Form("name"), c.R.FormValue("password"))
	if e, ok := err.(*Err); ok {
		return s.render(c, e.Code, "login.html", "Sign in", map[string]any{"Next": c.Form("next"), "Error": e.Msg, "Name": c.Form("name")})
	} else if err != nil {
		return err
	}
	if err := s.openSession(c, id); err != nil {
		return err
	}
	next := c.Form("next")
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.ContainsAny(next, "\\\r\n\t") {
		next = "/"
	}
	return c.Go(next)
}

func (s *Server) logout(c *Ctx) error {
	if ck, err := c.R.Cookie(s.cookie()); err == nil {
		s.DB.Exec("DELETE FROM sessions WHERE hash = ?", auth.Hash(ck.Value))
	}
	s.setCookie(c, "", -1)
	return c.Go("/login")
}

var userRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,38}$`)

func checkNewUser(name, password string) error {
	if !userRe.MatchString(name) {
		return fail(400, "Names use letters, digits, - and _ (39 at most)")
	}
	return checkPassword(password)
}

func checkPassword(p string) error {
	if len(p) < 10 || len(p) > 1000 {
		return fail(400, "The password needs at least 10 characters")
	}
	return nil
}

func (s *Server) setupOK(c *Ctx) error {
	if s.owned.Load() || auth.Hash(c.Form("key")) != auth.Hash(s.setup) {
		return fail(404, "This setup link is not valid: look for it in the server log")
	}
	return nil
}

func (s *Server) setupPage(c *Ctx) error {
	if err := s.setupOK(c); err != nil {
		return err
	}
	return s.ok(c, "join.html", "Create the owner account", map[string]any{"Key": c.Form("key"), "Action": "/setup"})
}

func (s *Server) setupOwner(c *Ctx) error {
	if err := s.setupOK(c); err != nil {
		return err
	}
	name, pw := c.Form("name"), c.R.FormValue("password")
	if err := checkNewUser(name, pw); err != nil {
		return err
	}
	res, err := s.DB.Exec("INSERT INTO users(name, password, is_owner, created_at) VALUES (?,?,1,?)", name, auth.HashPassword(pw), store.Now())
	if store.IsUnique(err) {
		return fail(409, "The owner account already exists")
	} else if err != nil {
		return err
	}
	s.owned.Store(true)
	id, _ := res.LastInsertId()
	if err := s.openSession(c, id); err != nil {
		return err
	}
	return c.Go("/")
}

func (s *Server) invitePage(c *Ctx) error {
	if err := s.checkInvite(c); err != nil {
		return err
	}
	return s.ok(c, "join.html", "Create your account", map[string]any{"Action": c.R.URL.Path})
}

func (s *Server) join(c *Ctx) error {
	name, pw := c.Form("name"), c.R.FormValue("password")
	if err := checkNewUser(name, pw); err != nil {
		return err
	}
	if err := s.checkInvite(c); err != nil {
		return err
	}
	hash := auth.HashPassword(pw)
	var id int64
	err := s.DB.Tx(func(tx *sql.Tx) error {
		res, err := tx.Exec("UPDATE invites SET used_at = ? WHERE hash = ? AND used_at IS NULL AND expires_at > ?", store.Now(), auth.Hash(c.R.PathValue("key")), store.Now())
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return fail(404, "This invitation was already used or has expired")
		}
		res, err = tx.Exec("INSERT INTO users(name, password, created_at) VALUES (?,?,?)", name, hash, store.Now())
		if store.IsUnique(err) {
			return fail(409, "This name is already taken")
		} else if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		return err
	})
	if err != nil {
		return err
	}
	if err := s.openSession(c, id); err != nil {
		return err
	}
	return c.Go("/")
}

// checkInvite keeps strangers from making the server hash passwords for nothing.
func (s *Server) checkInvite(c *Ctx) error {
	var one int
	if s.DB.QueryRow("SELECT 1 FROM invites WHERE hash = ? AND used_at IS NULL AND expires_at > ?", auth.Hash(c.R.PathValue("key")), store.Now()).Scan(&one) != nil {
		return fail(404, "This invitation was already used or has expired")
	}
	return nil
}

type keyInfo struct {
	ID              int64
	Name            string
	Created, UsedAt int64
}

func (s *Server) accountPage(c *Ctx, fresh string) error {
	keys, err := store.List(s.DB, func(r store.Scanner) (keyInfo, error) {
		var k keyInfo
		return k, r.Scan(&k.ID, &k.Name, &k.Created, &k.UsedAt)
	}, "SELECT id, name, created_at, COALESCE(used_at, 0) FROM tokens WHERE user_id = ? ORDER BY id DESC", c.U.ID)
	if err != nil {
		return err
	}
	return s.ok(c, "account.html", "Account", map[string]any{"Keys": keys, "Fresh": fresh})
}

func (s *Server) createKey(user int64, name string) (string, error) {
	if name == "" || len(name) > 100 {
		return "", fail(400, "Give the key a name, like the name of the computer")
	}
	key := auth.NewKey("dpz_")
	_, err := s.DB.Exec("INSERT INTO tokens(user_id, name, hash, created_at) VALUES (?,?,?,?)", user, name, auth.Hash(key), store.Now())
	return key, err
}

func (s *Server) addKey(c *Ctx) error {
	key, err := s.createKey(c.U.ID, c.Form("name"))
	if err != nil {
		return err
	}
	if c.Form("for") == "mcp" {
		return s.ok(c, "mcp.html", "MCP", map[string]any{"Tab": "mcp", "Doc": "mcp", "Fresh": key})
	}
	return s.accountPage(c, key)
}

func (s *Server) deleteKey(c *Ctx) error {
	if _, err := s.DB.Exec("DELETE FROM tokens WHERE id = ? AND user_id = ?", c.Int("id"), c.U.ID); err != nil {
		return err
	}
	return c.Go("/account")
}

// changePassword signs every other browser out; access keys stay valid.
func (s *Server) changePassword(c *Ctx) error {
	if _, err := s.checkLogin(c.R, c.U.Name, c.R.FormValue("current")); err != nil {
		return err
	}
	pw := c.R.FormValue("password")
	if err := checkPassword(pw); err != nil {
		return err
	}
	if _, err := s.DB.Exec("UPDATE users SET password = ? WHERE id = ?", auth.HashPassword(pw), c.U.ID); err != nil {
		return err
	}
	if _, err := s.DB.Exec("DELETE FROM sessions WHERE user_id = ?", c.U.ID); err != nil {
		return err
	}
	if err := s.openSession(c, c.U.ID); err != nil {
		return err
	}
	return c.Go("/account")
}

func (s *Server) membersPage(c *Ctx, link string) error {
	users, err := s.members()
	if err != nil {
		return err
	}
	return s.ok(c, "members.html", "Members", map[string]any{"Users": users, "Link": link})
}

func (s *Server) members() ([]store.User, error) {
	return store.List(s.DB, store.ScanUser, "SELECT "+store.UserCols+" FROM users u WHERE disabled_at IS NULL ORDER BY is_owner DESC, name")
}

func (s *Server) invite(c *Ctx) error {
	key := auth.NewKey("")
	if _, err := s.DB.Exec("INSERT INTO invites(hash, expires_at) VALUES (?,?)", auth.Hash(key), time.Now().Add(7*24*time.Hour).Unix()); err != nil {
		return err
	}
	return s.membersPage(c, s.URL+"/invite/"+key)
}

// removeMember keeps the row: issues and comments still show who wrote them.
func (s *Server) removeMember(c *Ctx) error {
	id := c.Int("id")
	if id == c.U.ID {
		return fail(400, "The owner cannot be removed")
	}
	err := s.DB.Tx(func(tx *sql.Tx) error {
		for _, q := range []string{"DELETE FROM sessions WHERE user_id = ?", "DELETE FROM tokens WHERE user_id = ?", "DELETE FROM access WHERE user_id = ?",
			"UPDATE users SET disabled_at = unixepoch(), password = '' WHERE id = ? AND is_owner = 0"} {
			if _, err := tx.Exec(q, id); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	return c.Go("/members")
}

// ResetPassword is run from the server's own shell.
func ResetPassword(db *store.DB, name string) (string, error) {
	pw := auth.NewKey("")[:20]
	res, err := db.Exec("UPDATE users SET password = ? WHERE name = ? AND disabled_at IS NULL", auth.HashPassword(pw), name)
	if err != nil {
		return "", err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return "", errNotFound
	}
	_, err = db.Exec("DELETE FROM sessions WHERE user_id = (SELECT id FROM users WHERE name = ?)", name)
	return pw, err
}
