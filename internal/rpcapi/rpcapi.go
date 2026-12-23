// Package rpcapi serves the Web UI's Connect API. It is the only package that
// knows the generated types.
package rpcapi

import (
	"net/http"
	"time"

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/rpc/letterati/v1/letterativ1connect"
)

// Prefix is the path every service is served under.
const Prefix = "/rpc"

// Options is what the API needs.
type Options struct {
	Clock     clock.Clock
	Version   string
	StartedAt time.Time
}

// Handler serves every service under Prefix.
func Handler(o Options) http.Handler {
	mux := http.NewServeMux()
	mux.Handle(letterativ1connect.NewSystemServiceHandler(&system{o}))
	return http.StripPrefix(Prefix, mux)
}
