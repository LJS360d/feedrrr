package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"os/user"
	"strings"
	"syscall"

	"dev.kaesebrot.eu/go/feedrrr/internal/config"
	"dev.kaesebrot.eu/go/feedrrr/internal/rss"
	"dev.kaesebrot.eu/go/feedrrr/internal/scheduler"
	"dev.kaesebrot.eu/go/feedrrr/internal/sinks"
	"dev.kaesebrot.eu/go/feedrrr/internal/utility"
	"github.com/nicholas-fedor/shoutrrr/pkg/router"
)

var (
	Version = "v0.0.1-dev"
	GitHash = "0000000000000000000000000000000000000000"
)

func parseLogLevelFromString(levelStr string) (slog.Level, error) {
	switch strings.ToLower(levelStr) {
	case "debug":
		return slog.LevelDebug, nil
	case "warn":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	case "info", "":
		return slog.LevelInfo, nil
	default:
		return slog.LevelInfo, fmt.Errorf("Couldn't parse '%s' as a valid log level, defaulting to 'info'", levelStr)
	}
}

func main() {
	var configFileOverride, logLevelStr string
	flag.StringVar(&configFileOverride, "c", "", "Explicitly set path to config file")
	flag.StringVar(&configFileOverride, "config", "", "Explicitly set path to config file")
	flag.StringVar(&logLevelStr, "l", "", "Set the log level string")
	flag.StringVar(&logLevelStr, "loglevel", "", "Set the log level string")

	flag.Parse()

	if l := os.Getenv("LOG_LEVEL"); l != "" {
		logLevelStr = l
	}

	logLevel, err := parseLogLevelFromString(logLevelStr)
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{
		Level: logLevel,
	}))
	slog.SetDefault(logger)
	if err != nil {
		slog.Warn(err.Error())
	}

	logStartup()
	slog.Debug("Using slog with specified level", "loglevel", logLevel)

	if configFileOverride != "" {
		err := utility.CheckFileAccess(configFileOverride)
		if err != nil {
			utility.HandleErr("Couldn't open explicitly defined config file!", err)
		}
	}

	c, err := config.ParseConfig("feedrrr", configFileOverride)
	if err != nil {
		utility.HandleErr("Error parsing config", err)
	}
	jobSinks := make(map[string]*router.ServiceRouter)
	jobURLs := make(map[string][]string)
	err = sinks.SetupSinks(&jobSinks, jobURLs, c)
	if err != nil {
		utility.HandleErr("Error setting up sinks", err)
	}

	rss.SetSendGap(c.SendGap)
	rss.SetMaxFetchesPerHost(int(c.MaxFetchesPerHost))
	rss.FetchGap = c.FetchGap
	sendGap := c.SendGap
	if sendGap <= 0 {
		sendGap = rss.DefaultSendGap
	}
	slog.Info("Loaded config",
		"jobs", len(c.Jobs),
		"sinks", len(c.Sinks),
		"send_gap", sendGap,
		"max_concurrent_jobs", c.MaxConcurrentJobs,
		"max_fetches_per_host", c.MaxFetchesPerHost,
		"fetch_gap", c.FetchGap,
		"state_dir", c.StateDir,
	)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	s, err := scheduler.SetupJobs(ctx, c, &jobSinks, jobURLs)
	if err != nil {
		utility.HandleErr("Error setting up scheduled jobs", err)
	}

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)

	s.Start()
	slog.Info("Scheduler started")

	sig := <-sigChan
	slog.Info("Shutting down, waiting for running jobs to save their state", "signal", sig.String(), "timeout", scheduler.StopTimeout)

	// cancel fetches still in flight (initial ones included); running jobs
	// keep what they sent and mark the rest for retry
	cancel()
	err = s.Shutdown()
	if err != nil {
		utility.HandleErr("Jobs still running at shutdown, their state may be stale (items could be resent)", err)
	}
	slog.Info("Shutdown complete")
}

func logStartup() {
	wd, err := os.Getwd()
	if err != nil {
		panic(err)
	}

	currentUser, err := user.Current()
	if err != nil {
		panic(err)
	}

	hostname, err := os.Hostname()
	if err != nil {
		panic(err)
	}

	slog.Info("Starting up",
		slog.String("working_dir", wd),
		slog.Group("user",
			slog.String("name", currentUser.Username),
			slog.String("uid", currentUser.Uid),
			slog.String("gid", currentUser.Gid),
		),
		"args", os.Args,
		slog.String("hostname", hostname),
		slog.Int("pid", os.Getpid()),
		"version", Version, "gitHash", GitHash,
	)
}
