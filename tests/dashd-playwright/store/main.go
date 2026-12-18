// store: lend the dashd suite a store endpoint.
//
// Starts the store tests' own container, prints its environment as one JSON
// line and removes the container on SIGTERM. The seed and dashd run with that
// environment, so they dial the same endpoint.
package main

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/kronael/arizuko/objstore/dynstore"
	"github.com/kronael/arizuko/objstore/dynstore/dyntest"
)

func main() {
	if err := dyntest.Setup(); err != nil {
		log.Fatalf("store: %v", err)
	}
	defer dyntest.Shutdown()
	env := map[string]string{}
	for _, k := range []string{dynstore.EnvURL, dynstore.EnvRegion, dynstore.EnvKeyID, dynstore.EnvSecret} {
		env[k] = os.Getenv(k)
	}
	b, _ := json.Marshal(env)
	fmt.Println(string(b))
	c := make(chan os.Signal, 1)
	signal.Notify(c, syscall.SIGTERM, syscall.SIGINT)
	<-c
}
