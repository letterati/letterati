// A Kibotos Cloud for the browser tests. Its machines are containers, made by the
// keeper that listens at the socket named second, and what else happens there is told
// at /control.
package main

import (
	"context"
	"fmt"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	kibotos "github.com/felinics/kibotos-sdk/sdks/go"

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/keeper"
	"github.com/letterati/letterati/internal/space/kibotostest"
)

func main() {
	address := os.Args[1]
	s := kibotostest.New(context.Background(), keeper.NewClient(os.Args[2]), nil, clock.Real{}, slog.New(slog.DiscardHandler))
	s.URL = "http://" + address
	letGo := func() {}
	control := http.NewServeMux()
	control.HandleFunc("POST /control/key", func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprint(w, s.AddKey("Letterati", strings.Fields(r.FormValue("scopes"))...))
	})
	control.HandleFunc("POST /control/kill", func(_ http.ResponseWriter, r *http.Request) { s.Kill(r.FormValue("key")) })
	control.HandleFunc("POST /control/hold", func(_ http.ResponseWriter, r *http.Request) {
		letGo = s.Hold(kibotos.WorkspaceStatus(r.FormValue("status")))
	})
	control.HandleFunc("POST /control/go", func(http.ResponseWriter, *http.Request) { letGo() })
	control.HandleFunc("POST /control/lose", func(w http.ResponseWriter, r *http.Request) {
		if err := s.Lose(r.Context(), r.FormValue("id")); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	})
	control.Handle("/", s)
	l, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", address)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("ready")
	server := &http.Server{Handler: control, ReadHeaderTimeout: 10 * time.Second}
	log.Fatal(server.Serve(l))
}
