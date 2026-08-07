// microchat is a lightweight TUI chat client for open models served through
// Hugging Face Inference Providers.
package main

import (
	"flag"
	"fmt"
	"os"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/mitchcrum/microchat/internal/api"
	"github.com/mitchcrum/microchat/internal/config"
	"github.com/mitchcrum/microchat/internal/session"
	"github.com/mitchcrum/microchat/internal/ui"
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

	token := config.ResolveToken(cfg.Token)
	if token == "" {
		fmt.Fprintln(os.Stderr, `microchat needs a Hugging Face API token.

Create a fine-grained token with the "Make calls to Inference Providers"
permission at:

    https://huggingface.co/settings/tokens/new?ownUserPermissions=inference.serverless.write&tokenType=fineGrained

Then provide it one of these ways:
  - export HF_TOKEN=hf_...
  - add 'token = "hf_..."' to `+config.Dir()+`/config.toml
  - log in with the hf CLI (hf auth login)`)
		os.Exit(1)
	}

	client := api.NewClient(token)
	store := session.NewStore(config.DataDir())

	defaultParams := session.GenParams{
		Temperature:  cfg.Params.Temperature,
		MaxTokens:    cfg.Params.MaxTokens,
		SystemPrompt: cfg.Params.SystemPrompt,
	}
	model := cfg.DefaultModel
	if modelFlag != "" {
		model = modelFlag
	}
	newSession := func() *session.Session {
		return session.New(model, cfg.DefaultProvider, nil, 0, false, defaultParams)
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

	app := ui.NewApp(cfg, client, store, config.CacheDir(), sess, openSessions)
	p := tea.NewProgram(app, tea.WithAltScreen(), tea.WithMouseCellMotion())
	if _, err := p.Run(); err != nil {
		fatalf("%v", err)
	}
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "microchat: "+format+"\n", args...)
	os.Exit(1)
}
