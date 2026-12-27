// A Lark for the browser tests, with the phone in the user's hand: what they do
// with it is told at /control. It says a word once it can be asked.
package main

import (
	"cmp"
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
	// What happens in a group: somebody brings the app in or takes it out, or says
	// something, which names the app if that is asked for. Without an id it is the user.
	control.HandleFunc("POST /control/group", func(_ http.ResponseWriter, r *http.Request) {
		g, by := s.GroupOf(r.FormValue("group")), cmp.Or(r.FormValue("id"), larktest.Me)
		if g == nil {
			g = s.Group(r.FormValue("group"), r.FormValue("called"), nil)
		}
		if name := r.FormValue("name"); name != "" {
			g.Joins(by, name)
		}
		switch r.FormValue("do") {
		case "bring":
			g.Bring(latest, by, true)
		case "take":
			g.Take(latest, by, true)
		case "say":
			text, names := r.FormValue("text"), []string(nil)
			if r.FormValue("named") != "" {
				text, names = "@_user_1 "+text, []string{latest.ID}
			}
			g.Say(larktest.Words(by, text, names...))
		}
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
