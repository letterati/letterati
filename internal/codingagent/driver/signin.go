package driver

import (
	"strings"
)

// Coder is a Driver whose program can have the user sign in with a code, on a page of the
// vendor's that they open wherever they are. With the others they sign in in a terminal.
type Coder interface {
	Driver
	// SignIn is what the Space's shell runs for that, and what it reads first. Its input
	// is kept open for as long as it is to wait for the user.
	SignIn() (command, input string)
	// SignedIn reads what that has printed until now.
	SignedIn(output string) Code
}

// Code is what a user signs in with.
type Code struct {
	URL, Code string
	// Over says that it counts no more: somebody is signed in, unless Failed is why not.
	Over   bool
	Failed Reason
}

// SignIn has app-server ask for a code, as Codex's own `codex login --device-auth` does,
// which prints it for people alone.
func (codex) SignIn() (command, input string) {
	var ask strings.Builder
	for _, line := range append(codexHello(), map[string]any{"id": codexSignsIn, "method": "account/login/start", "params": map[string]any{"type": "chatgptDeviceCode"}}) {
		ask.Write(append(mustJSON(line), '\n'))
	}
	return codexThere + "exec codex app-server 2>/dev/null", ask.String()
}

const codexSignsIn = "sign-in"

func (codex) SignedIn(output string) Code {
	var c Code
	for line := range strings.Lines(output) {
		var l struct {
			ID     string `json:"id"`
			Method string `json:"method"`
			Result struct {
				URL  string `json:"verificationUrl"`
				Code string `json:"userCode"`
			} `json:"result"`
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
			Params struct {
				Success bool   `json:"success"`
				Error   string `json:"error"`
			} `json:"params"`
		}
		if !strings.HasSuffix(line, "\n") || !understood([]byte(line), &l) {
			continue
		}
		switch {
		case l.ID == codexSignsIn && l.Error != nil:
			c.Over, c.Failed = true, reasonIn(l.Error.Message)
		case l.ID == codexSignsIn:
			c.URL, c.Code = l.Result.URL, l.Result.Code
		case l.Method == "account/login/completed":
			if c.Over = true; !l.Params.Success {
				c.Failed = reasonIn(l.Params.Error)
			}
		}
	}
	return c
}
