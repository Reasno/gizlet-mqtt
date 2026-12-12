package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"gizlet-ha-mqtt/internal/service"
)

var version = "0.1.8"

func stateDir() string {
	if dir := os.Getenv("GIZLET_STATE_DIR"); dir != "" {
		return dir
	}
	return filepath.Join(os.TempDir(), "gizlet-ha-mqtt")
}

func main() {
	log.SetFlags(log.LstdFlags)
	if len(os.Args) > 1 && os.Args[1] == "settings" {
		if err := settings(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	config := flag.String("config", filepath.Join(stateDir(), "config.json"), "MQTT configuration")
	runtime := flag.String("runtime-dir", os.Getenv("GIZLET_RUNTIME_DIR"), "service runtime folder")
	sample := flag.Bool("sample", false, "print one observed state without connecting to MQTT")
	printVersion := flag.Bool("version", false, "print version")
	flag.Parse()
	if flag.NArg() != 0 {
		log.Fatal("unexpected arguments")
	}
	if *printVersion {
		fmt.Println(version)
		return
	}
	if *sample {
		cfg, err := service.LoadConfig(*config)
		if err != nil {
			log.Fatal(err)
		}
		lang := service.LoadLauncherLanguage(filepath.Dir(*config))
		state := service.Observe(service.SystemPaths(), cfg, lang, time.Now())
		state.Diagnostics.ServiceVersion = version
		_ = json.NewEncoder(os.Stdout).Encode(state)
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := service.Run(ctx, *config, *runtime, version, service.SystemPaths()); err != nil {
		log.Fatal(err)
	}
}
