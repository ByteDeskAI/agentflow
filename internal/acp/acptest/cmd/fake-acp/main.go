// Command fake-acp is a standalone fake ACP agent for the phase 6 to 10B
// demos (ADR, "Phase 6 demo and gate" to "Phase 10B demo and gate"). It is built only by hand:
//
//	go build -o "$T/bin/fake-acp" ./internal/acp/acptest/cmd/fake-acp
//
// Flags:
//
//	--version            print "fake-acp 1.2.3" and exit
//	--mode=ok            answer initialize with ACP v1 (the default)
//	--mode=auth          answer initialize with error -32000 (auth required)
//	--mode=v2            answer with protocolVersion 2
//	--mode=hang          never answer
//	--mode=exit          exit before answering
//	--mode=garbage       write a line that is not JSON-RPC
//	--mode=session-demo  answer initialize like ok, then play the demo session
//	--mode=session-nested  a session whose terminals start agentflow and read answer.key
//	--mode=session-hang  a session that asks for permission and waits for cancel
//	--mode=session-auth  a session whose session/new fails with -32000
//	--mode=draft         a draft: a valid answer for the prompt's feature, end_turn
//	--mode=draft-invalid a draft answer that fails the feature's checks, with an
//	                     unknown key, hidden characters and a token shape
//	--mode=draft-hostile fs reads and writes, a terminal and permission requests,
//	                     then a read tool call it ran itself, then a valid answer
//	--mode=draft-garbage prose with two JSON objects, end_turn
//	--mode=draft-hang    a draft that waits until session/cancel
//	--mode=review        a review answer: two findings, one by file index, one
//	                     for the whole change
//	--mode=review-invalid  a review answer with a file index out of range, an
//	                     unknown severity and 51 findings
//	--mode=compare-edit  appends a line to notes.txt with its own write, reports
//	                     an edit tool call without asking, end_turn
//	--mode=multi-turn    every prompt on one session: a message naming the turn,
//	                     end_turn; a draft line plays the valid draft answer;
//	                     session/load replays two updates and a read, then answers
//	--mode=delegate-demo reads a file, asks to write one, asks for terminals
//	                     `agentflow delegate --repo x y` and `git -C HOME commit`
//	--mode=resume        loadSession true; session/load replays three updates and
//	                     a read, then answers; each prompt turn plays one message
//	--mode=resume-noload loadSession false; session/load gets -32601
//	--mode=ci-fix        like multi-turn; on a prompt holding the ci draft line
//	                     it first asks to write notes.txt, .git/hooks/pre-commit
//	                     and .claude/settings.json, then plays the valid ci answer
//	--home=DIR           HOME in --mode=delegate-demo (default "unknown")
//	--log=FILE           append what the fake receives (acptest.LogEntry) to FILE,
//	                     with the AGENTFLOW_SESSION_REPO value as session_repo;
//	                     the session modes write it to stderr without --log
//	--status=in          a sign-in status command: exit 0 (signed in)
//	--status=out         a sign-in status command: print "Not logged in", exit 1
package main

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/Helms-AI/agentflow/internal/acp"
	"github.com/Helms-AI/agentflow/internal/acp/acptest"
	"github.com/Helms-AI/agentflow/internal/jsonrpc"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	mode := "ok"
	logFile, home := "", ""
	for _, a := range args {
		switch {
		case a == "--version":
			fmt.Println("fake-acp 1.2.3")
			return 0
		case a == "--status=in":
			return 0
		case a == "--status=out":
			fmt.Println("Not logged in")
			return 1
		case strings.HasPrefix(a, "--status="):
			return 2
		case strings.HasPrefix(a, "--mode="):
			mode = strings.TrimPrefix(a, "--mode=")
		case strings.HasPrefix(a, "--log="):
			logFile = strings.TrimPrefix(a, "--log=")
		case strings.HasPrefix(a, "--home="):
			home = strings.TrimPrefix(a, "--home=")
		}
	}
	s := acptest.Script{Log: logFile}
	if script, ok := acptest.SessionModeScripts[mode]; ok {
		s.Session = script()
		s.Session.Home = home
		s.LogStderr = true
		mode = "ok" // the probe's plain initialize is answered like --mode=ok
	}
	switch mode {
	case "ok":
	case "auth":
		s.InitializeError = &jsonrpc.Error{Code: acp.CodeAuthRequired, Message: "Authentication required"}
	case "v2":
		r := acptest.OK()
		r.ProtocolVersion = 2
		s.Initialize = &r
	case "hang":
		s.Delay = 24 * time.Hour
	case "exit":
		s.ExitBefore = true
	case "garbage":
		s.Garbage = true
	default:
		fmt.Fprintf(os.Stderr, "fake-acp: unknown mode %q\n", mode)
		return 2
	}
	return acptest.Run("fake-acp", s, nil, os.Stdin, os.Stdout, os.Stderr)
}
