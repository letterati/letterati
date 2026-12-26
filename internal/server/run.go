package server

import "net/http"

// RunPath is where the document is in which a page of a coding agent's runs. The
// page that shows it gives it the HTML, so that what runs is what the user saw, and
// nothing of it is ever kept here or served.
const RunPath = "/run"

// runPolicy shuts that document in. As a sandbox without allow-same-origin it has an
// origin of its own, so that it reaches neither the page around it nor the session,
// and it may load nothing from anywhere: what it needs has to be in it. It is the
// document's own and stays when the document is written anew; what a page passes to a
// frame by srcdoc or as a blob would have the policy of the page instead, under which
// no script of it runs. The page itself lets no frame leave Letterati, so it cannot
// go elsewhere either. A connection between browsers (WebRTC) is what no policy
// stops: a page that means ill can give away what is typed into it.
const runPolicy = "sandbox allow-scripts allow-forms; default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; " +
	"img-src data: blob:; font-src data:; media-src data: blob:; base-uri 'none'; form-action 'none'; frame-ancestors 'self'"

// runs asks for the HTML and becomes it. A page that loads itself anew begins here
// again, and is given the same.
const runs = `<!doctype html>
<meta charset="utf-8" />
<script>
  addEventListener("message", ({ source, data }) => {
    if (source !== parent || typeof data !== "string") return
    document.open()
    document.write(data)
    document.close()
  })
  parent.postMessage("ready", "*")
</script>
`

func serveRun(w http.ResponseWriter, _ *http.Request) {
	h := w.Header()
	h.Set("Content-Security-Policy", runPolicy)
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-cache")
	_, _ = w.Write([]byte(runs))
}
