// microchat is a lightweight TUI chat client for open models served through
// Hugging Face Inference Providers.
package main

import (
	"flag"
	"fmt"
	"os"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/M-McCallum/microchat/internal/api"
	"github.com/M-McCallum/microchat/internal/config"
	"github.com/M-McCallum/microchat/internal/session"
	"github.com/M-McCallum/microchat/internal/ui"
)

var version = "dev" // set via -ldflags "-X main.version=..."

func main() {
	var (
		contFlag    bool
		resumeFlag  bool
		modelFlag   string
		versionFlag bool
	)
	flag.BoolVar(&contFlag, "continue", false, "resume the most recent session")
	flag.BoolVar(&contFlag, "c", false, "shorthand for --continue")
	flag.BoolVar(&resumeFlag, "resume", false, "pick a session to resume (or pass a session id)")
	flag.BoolVar(&resumeFlag, "r", false, "shorthand for --resume")
	flag.StringVar(&modelFlag, "model", "", "model to start with (org/model)")
	flag.StringVar(&modelFlag, "m", "", "shorthand for --model")
	flag.BoolVar(&versionFlag, "version", false, "print version and exit")
	flag.Parse()

	if versionFlag {
		fmt.Println("microchat", version)
		return
	}

	cfg, err := config.Load()
	if err != nil {
		fatalf("could not read config (%s): %v", config.Dir(), err)
	}

	// A missing token is handled in-app: the UI opens on a token setup
	// screen that validates and stores it.
	token := config.ResolveToken(cfg.Token)
	client := api.NewClient(token)
	store := session.NewStore(config.DataDir())

	defaultParams := session.GenParams{
		Temperature:  cfg.Params.Temperature,
		MaxTokens:    cfg.Params.MaxTokens,
		SystemPrompt: cfg.Params.SystemPrompt,
	}
	// Start on the model the user last picked in-app; -m and, failing both,
	// the config default win in that order.
	model, provider := cfg.DefaultModel, cfg.DefaultProvider
	if st := config.LoadState(); st.LastModel != "" {
		model, provider = st.LastModel, st.LastProvider
	}
	if modelFlag != "" {
		model, provider = modelFlag, cfg.DefaultProvider
	}
	newSession := func() *session.Session {
		return session.New(model, provider, nil, 0, false, defaultParams)
	}

	var sess *session.Session
	openSessions := false
	switch {
	case contFlag:
		latest, err := store.Latest()
		if err != nil {
			fatalf("could not read sessions: %v", err)
		}
		if latest != nil {
			sess = latest
		} else {
			sess = newSession()
		}
	case resumeFlag && flag.Arg(0) != "":
		sess, err = store.Load(flag.Arg(0))
		if err != nil {
			fatalf("could not load session %q: %v", flag.Arg(0), err)
		}
	case resumeFlag:
		sess = newSession()
		openSessions = true
	default:
		sess = newSession()
	}

	app := ui.NewApp(cfg, client, store, config.CacheDir(), sess, openSessions, token == "")
	p := tea.NewProgram(app, tea.WithAltScreen(), tea.WithMouseCellMotion())
	if _, err := p.Run(); err != nil {
		fatalf("%v", err)
	}
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "microchat: "+format+"\n", args...)
	os.Exit(1)
}
