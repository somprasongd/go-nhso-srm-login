package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"time"

	"github.com/somprasongd/go-nhso-srm-login/pkg/agent"
	"github.com/somprasongd/go-nhso-srm-login/pkg/model"
	"github.com/somprasongd/go-nhso-srm-login/pkg/server"
	"github.com/somprasongd/go-nhso-srm-login/pkg/util"
)

// version is the release without the v, written at build time with
// -ldflags "-X main.version=<version>".
var version = "dev"

// readerRetryInterval is how long to wait before the card reader is asked again
// after it failed, such as it is unplugged.
const readerRetryInterval = 2 * time.Second

func main() {
	var (
		showVersion = flag.Bool("version", false, "print the version and exit")
		configFile  = flag.String("config", "", "file with NAME=value lines; a variable that is set in the environment keeps its value")
		logFile     = flag.String("log", "", "also append the log to this file, for an agent that starts at login and has no window")
	)
	flag.Parse()
	if *showVersion {
		fmt.Println(version)
		return
	}
	// a login entry is written once for every user, so the log can be in a directory of its own
	*logFile = util.ExpandPath(*logFile)
	*configFile = util.ExpandPath(*configFile)

	// the log comes first, so that an error in the config file is in the log of an agent without a window
	if *logFile != "" {
		f, err := util.OpenLog(*logFile)
		if err != nil {
			log.Fatalf("log file: %v", err)
		}
		defer f.Close()
		log.SetOutput(io.MultiWriter(os.Stderr, f))
	}
	if *configFile != "" {
		if err := util.LoadEnvFile(*configFile); err != nil {
			log.Fatalf("config file: %v", err)
		}
	}
	log.Printf("nhso-srm-login-agent %s", version)

	// 127.0.0.1 serves only this computer. 9898 is the port of go-thai-smartcard, both agents may be on the same machine
	listen := util.GetEnv("SMC_AGENT_LISTEN", "127.0.0.1:9899")
	origins := util.GetEnvList("SMC_ALLOWED_ORIGINS", ",")
	if len(origins) == 0 {
		log.Println("SMC_ALLOWED_ORIGINS is not set, so every web page can connect and login with the card")
	}

	// Ctrl+C stops the agent
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	broadcast := make(chan model.Message)
	ag := agent.New()

	// the web server is needed by every login, the agent can not work without it
	go func() {
		err := server.Serve(server.ServerConfig{
			Listen:         listen,
			AllowedOrigins: origins,
			Broadcast:      broadcast,
			Login:          ag.LoginMessage,
		})
		log.Fatalf("web server error: %v", err)
	}()

	for ctx.Err() == nil {
		err := ag.Start(ctx, broadcast)
		if err == nil || ctx.Err() != nil {
			break
		}
		log.Printf("Error occurred in daemon process (%v), wait %v to retry or press Ctrl+C to exit.", err, readerRetryInterval)
		broadcast <- model.Message{Event: model.EventSrmError, Payload: model.SrmError{
			Message: fmt.Sprintf("เครื่องอ่านบัตรมีปัญหา (%v), กำลังลองใหม่", err),
			Reason:  "agent_error",
		}}
		select {
		case <-ctx.Done():
		case <-time.After(readerRetryInterval):
		}
	}
	log.Println("shutdown")
}
