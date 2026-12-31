package server

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"time"

	"golang.org/x/crypto/acme/autocert"
)

// Serve listens until ctx ends, then lets current requests finish.
func (s *Server) Serve(ctx context.Context) error {
	servers := []*http.Server{{Addr: s.Addr, Handler: s}}
	if s.TLS {
		m := &autocert.Manager{
			Prompt: autocert.AcceptTOS, Cache: autocert.DirCache(filepath.Join(s.Data, "certs")),
			HostPolicy: func(_ context.Context, host string) error {
				if host == s.base.Hostname() {
					return nil
				}
				if label, ok := s.siteLabel(host); ok {
					if _, ok := s.site(label); ok {
						return nil
					}
				}
				return errors.New("unknown host")
			},
		}
		servers = []*http.Server{{Addr: ":80", Handler: m.HTTPHandler(nil)}, {Addr: ":443", Handler: s, TLSConfig: m.TLSConfig()}}
	}
	s.CI.Start(ctx)
	s.Deploys.Start(ctx)
	go s.housekeeping(ctx)
	errs := make(chan error, len(servers))
	for _, h := range servers {
		h.ReadHeaderTimeout, h.IdleTimeout = 10*time.Second, 2*time.Minute
		go func() {
			if h.TLSConfig != nil {
				errs <- h.ListenAndServeTLS("", "")
			} else {
				errs <- h.ListenAndServe()
			}
		}()
	}
	var err error
	select {
	case err = <-errs:
	case <-ctx.Done():
	}
	stop, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	for _, h := range servers {
		h.Shutdown(stop)
	}
	return errors.Join(err, s.DB.Close())
}
