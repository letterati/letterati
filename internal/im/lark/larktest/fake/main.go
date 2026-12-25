// A Lark for the browser tests, with the phone in the user's hand: what they do
// with it is told at /control. It says a word once it can be asked.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/im/lark/larktest"
)

func main() {
	address := os.Args[1]
	s := larktest.On("http://"+address, clock.Real{}.Now)
	var latest *larktest.App
	control := http.NewServeMux()
	control.HandleFunc("POST /control/agree", func(_ http.ResponseWriter, r *http.Request) {
		latest = s.Agree(larktest.Lark)
		if n, err := strconv.Atoi(r.FormValue("status")); err == nil {
			latest.Status(n)
		}
	})
	control.HandleFunc("POST /control/say", func(_ http.ResponseWriter, r *http.Request) { s.Say(r.FormValue("state")) })
	control.HandleFunc("POST /control/write", func(_ http.ResponseWriter, r *http.Request) { latest.Write(r.FormValue("text")) })
	control.HandleFunc("POST /control/external", func(_ http.ResponseWriter, r *http.Request) {
		latest.Knows()
		latest.WriteAs(r.FormValue("id"), r.FormValue("name"), r.FormValue("text"))
	})
	control.HandleFunc("GET /control/sent", func(w http.ResponseWriter, _ *http.Request) {
		texts := []string{}
		for _, m := range latest.Sent() {
			texts = append(texts, m.Text())
		}
		_ = json.NewEncoder(w).Encode(texts)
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
