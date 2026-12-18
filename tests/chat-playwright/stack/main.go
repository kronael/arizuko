// stack: boot the chat suite's instance on this host.
//
// A store container (the store tests' own helper), the real routd and webd
// binaries, and the stub runed that answers turns. Seeds the people, agents,
// the atlas chat token and a 120-message conversation. Prints one JSON line
// when ready and stops everything on SIGTERM.
//
// dashd runs beside them and a small front stands in for proxyd's path routing,
// so the rail's links lead somewhere. People are named by the X-User-Sub header,
// which webd and dashd trust when no authd is configured.
//
// Usage: stack -data <dir> -bin <dir with routd, webd and dashd> -repo <checkout>
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore/dynstore/dyntest"
	"github.com/kronael/arizuko/routd"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/acl"
	"github.com/kronael/arizuko/store/chats"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/routes"
)

var folders = []string{"atlas", "atlas/search", "bistro", "main"}

func main() {
	data := flag.String("data", "", "DATA_DIR for the instance (required)")
	bin := flag.String("bin", "", "directory holding the routd and webd binaries (required)")
	repo := flag.String("repo", "", "arizuko checkout, for the core package (required)")
	flag.Parse()
	if *data == "" || *bin == "" || *repo == "" {
		log.Fatal("stack: -data, -bin and -repo are required")
	}

	_ = os.Setenv("STACK_LOGS", *data)
	if err := dyntest.Setup(); err != nil {
		log.Fatalf("stack: store: %v", err)
	}
	defer dyntest.Shutdown()
	defer cleanup()

	for _, f := range folders {
		if err := os.MkdirAll(filepath.Join(*data, "groups", f), 0o755); err != nil {
			log.Fatal(err)
		}
	}
	token := seed()

	routdPort, webdPort, dashdPort, stubPort := freePort(), freePort(), freePort(), freePort()
	env := append(os.Environ(),
		"DATA_DIR="+*data, "HOST_DATA_DIR="+*data, "HOST_APP_DIR="+*repo, "APP_SRC_DIR="+*repo,
		"ARIZUKO_DEV=true", "ARIZUKO_INSTANCE=chatpw", "SECRETS_KEY=playwrightplaywrightplaywright12",
		"ASSISTANT_NAME=arizuko",
		"LISTEN_ADDR=127.0.0.1:"+routdPort, "RUNED_URL=http://127.0.0.1:"+stubPort,
		"WEBD_LISTEN=127.0.0.1:"+webdPort, "WEBD_URL=http://127.0.0.1:"+webdPort,
		"ROUTER_URL=http://127.0.0.1:"+routdPort,
		"STUB_PORT="+stubPort,
		"MEDIA_ENABLED=true", "MEDIA_MAX_FILE_BYTES=1048576",
		"DASH_PORT=:"+dashdPort, "PROXYD_URL=http://127.0.0.1:"+stubPort, "ONBOD_URL=http://127.0.0.1:"+stubPort,
		// One browser, many sends: the rate ceilings are for the internet.
		"CHAT_ANON_DOS_RPM=100000", "WEBHOOK_RATE_WEB=100000", "WEBHOOK_RATE_HOOK=100000",
	)
	spawn(env, "stub", "python3", "-I", filepath.Join(*repo, "tests", "chat-playwright", "runed_stub.py"))
	waitHTTP("http://127.0.0.1:" + stubPort + "/health")
	spawn(env, "routd", filepath.Join(*bin, "routd"))
	waitHTTP("http://127.0.0.1:" + routdPort + "/health")
	spawn(env, "webd", filepath.Join(*bin, "webd"))
	waitHTTP("http://127.0.0.1:" + webdPort + "/health")
	spawn(env, "dashd", filepath.Join(*bin, "dashd"))
	waitHTTP("http://127.0.0.1:" + dashdPort + "/health")

	front := serveFront(webdPort, dashdPort)
	out, _ := json.Marshal(map[string]string{"url": front, "token": token})
	fmt.Println(string(out))

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT)
	<-sig
}

// serveFront routes /dash/ to dashd and everything else to webd, the split
// proxyd makes. It returns the front's URL.
func serveFront(webdPort, dashdPort string) string {
	proxy := func(port string) http.Handler {
		u, _ := url.Parse("http://127.0.0.1:" + port)
		rp := httputil.NewSingleHostReverseProxy(u)
		rp.FlushInterval = -1
		return rp
	}
	webd, dashd := proxy(webdPort), proxy(dashdPort)
	mux := http.NewServeMux()
	mux.Handle("/", webd)
	mux.Handle("/dash/", dashd)
	mux.Handle("/dash/webd/", webd)
	port := freePort()
	ln, err := net.Listen("tcp", "127.0.0.1:"+port)
	if err != nil {
		log.Fatal(err)
	}
	go func() { _ = http.Serve(ln, mux) }()
	return "http://127.0.0.1:" + port
}

var children []*exec.Cmd

func spawn(env []string, name string, argv ...string) {
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Env = env
	logf, err := os.OpenFile(filepath.Join(os.Getenv("STACK_LOGS"), name+".log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		logf = os.Stderr
	}
	cmd.Stdout, cmd.Stderr = logf, logf
	if err := cmd.Start(); err != nil {
		log.Fatalf("stack: start %s: %v", name, err)
	}
	children = append(children, cmd)
}

func cleanup() {
	for _, c := range children {
		_ = c.Process.Signal(syscall.SIGTERM)
	}
	for _, c := range children {
		_ = c.Wait()
	}
}

func waitHTTP(url string) {
	deadline := time.Now().Add(120 * time.Second)
	for time.Now().Before(deadline) {
		if r, err := http.Get(url); err == nil {
			_ = r.Body.Close()
			if r.StatusCode == 200 {
				return
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	cleanup()
	log.Fatalf("stack: %s never answered", url)
}

func freePort() string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	return fmt.Sprint(l.Addr().(*net.TCPAddr).Port)
}

// seed makes the agents, the people's grants, the atlas chat token, and one
// conversation of 120 messages. It returns the raw token.
func seed() string {
	rdb, err := routd.Open()
	if err != nil {
		log.Fatalf("stack: open routd's store: %v", err)
	}
	defer func() { _ = rdb.Close() }()
	st := rdb.Store
	now := time.Now().UTC()
	for _, f := range folders {
		if err := groups.PutGroupRow(st, core.Group{Folder: f, AddedAt: now, Product: "assistant"}); err != nil {
			log.Fatalf("stack: group %s: %v", f, err)
		}
	}
	for _, g := range []struct{ who, action, scope string }{
		{"op", "admin", "**"},
		{"google:op", "admin", "**"},
		{"alice", "interact", "atlas"},
		{"alice", "interact", "atlas/search"},
	} {
		if err := acl.PutACLRow(st, core.ACLRow{
			Principal: g.who, Action: g.action, Scope: g.scope, Effect: "allow",
			GrantedAt: core.TS(now), GrantedBy: "stack",
		}); err != nil {
			log.Fatalf("stack: grant %s: %v", g.who, err)
		}
	}
	raw := routes.GenRouteToken()
	if err := routes.InsertRouteToken(st, raw, routes.RouteToken{JID: "web:atlas", OwnerFolder: "atlas", CreatedAt: now}); err != nil {
		log.Fatalf("stack: chat token: %v", err)
	}
	base := now.Add(-3 * time.Hour)
	for i := range 120 {
		m := core.Message{
			ID: fmt.Sprintf("hist-%03d", i), ChatJID: "web:atlas", Topic: "history120",
			Timestamp: base.Add(time.Duration(i) * time.Second),
		}
		if i%2 == 0 {
			m.Sender, m.Name, m.Content = "op", "Op", fmt.Sprintf("question %03d", i/2)
		} else {
			m.BotMsg, m.Content = true, fmt.Sprintf("answer %03d", i/2)
		}
		if err := messages.PutMessage(st, m); err != nil {
			log.Fatalf("stack: history: %v", err)
		}
	}
	for i := range 60 {
		m := core.Message{
			ID: fmt.Sprintf("read-%03d", i), ChatJID: "web:atlas", Topic: "read60",
			Timestamp: base.Add(time.Hour + time.Duration(i)*time.Second),
		}
		if i%2 == 0 {
			m.Sender, m.Name, m.Content = "op", "Op", fmt.Sprintf("earlier question %03d", i/2)
		} else {
			m.BotMsg, m.Content = true, fmt.Sprintf("earlier answer %03d", i/2)
		}
		if err := messages.PutMessage(st, m); err != nil {
			log.Fatalf("stack: read60: %v", err)
		}
	}
	// A conversation of op's that alice must not see.
	if err := messages.PutMessage(st, core.Message{ID: "op-private", ChatJID: "web:atlas", Topic: "op-only", Sender: "op", Name: "Op", Content: "op's own question", Timestamp: now.Add(-time.Hour)}); err != nil {
		log.Fatal(err)
	}
	seedChatCases(st, now.Add(-50*time.Minute))
	// The seeded history is read, not waiting for the agent: the dispatch cursor
	// starts after it.
	cursor := messages.MessageCursor(core.Message{ID: "seed-cursor", Timestamp: now.Add(-30 * time.Minute)})
	if err := chats.SetAgentCursor(st, "web:atlas", cursor); err != nil {
		log.Fatalf("stack: cursor: %v", err)
	}
	return raw
}

// seedChatCases adds the conversations the page's edge cases open, each after
// the one before it, from at on.
//
//	notices40: 30 old failure notices, then 60 messages
//	ties75:    75 messages sharing one instant
//	retry2:    two requests, then a failure notice for the first
//	shared:    a conversation bob wrote in, and one line from another Op
func seedChatCases(st *store.Store, at time.Time) {
	put := func(m core.Message) {
		m.ChatJID = "web:atlas"
		if err := messages.PutMessage(st, m); err != nil {
			log.Fatalf("stack: seed %s: %v", m.ID, err)
		}
	}
	notice := func(id, topic, turn string, ts time.Time) {
		put(core.Message{ID: id, Topic: topic, BotMsg: true, Verb: "status", StatusPhase: "final", TurnID: turn,
			Content: "The agent could not finish this reply.", Timestamp: ts})
	}
	for i := range 30 {
		notice(fmt.Sprintf("n40-notice-%02d", i), "notices40", fmt.Sprintf("n40-turn-%02d", i), at.Add(time.Duration(i)*time.Millisecond))
	}
	for i := range 60 {
		m := core.Message{ID: fmt.Sprintf("n40-%02d", i), Topic: "notices40", Timestamp: at.Add(time.Second + time.Duration(i)*time.Millisecond)}
		if i%2 == 0 {
			m.Sender, m.Name, m.Content = "op", "Op", fmt.Sprintf("old question %02d", i/2)
		} else {
			m.BotMsg, m.Content = true, fmt.Sprintf("old answer %02d", i/2)
		}
		put(m)
	}
	tie := at.Add(2 * time.Second).Truncate(time.Millisecond)
	for i := range 75 {
		put(core.Message{ID: fmt.Sprintf("tie-%02d", i), Topic: "ties75", Sender: "op", Name: "Op", Content: fmt.Sprintf("tied %02d", i), Timestamp: tie})
	}
	put(core.Message{ID: "retry-1", Topic: "retry2", Sender: "op", Name: "Op", Content: "First request", TurnID: "retry-1", Timestamp: at.Add(3 * time.Second)})
	put(core.Message{ID: "retry-2", Topic: "retry2", Sender: "op", Name: "Op", Content: "Second request", TurnID: "retry-2", Timestamp: at.Add(3*time.Second + time.Millisecond)})
	notice("retry-notice", "retry2", "retry-1", at.Add(3*time.Second+2*time.Millisecond))
	put(core.Message{ID: "shared-1", Topic: "shared", Sender: "bob", Name: "Bob", Content: "Bob asks about the roadmap", Timestamp: at.Add(4 * time.Second)})
	put(core.Message{ID: "shared-2", Topic: "shared", BotMsg: true, Content: "Here is the roadmap.", Timestamp: at.Add(4*time.Second + time.Millisecond)})
	put(core.Message{ID: "shared-3", Topic: "shared", Sender: "op2", Name: "Op", Content: "Another Op adds a line", Timestamp: at.Add(4*time.Second + 2*time.Millisecond)})
}
