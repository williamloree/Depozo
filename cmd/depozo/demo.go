package main

import (
	"context"

	"github.com/williamloree/depozo/internal/server"
)

func seed(ctx context.Context, s *server.Server) error { return s.Seed(ctx) }
