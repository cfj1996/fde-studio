package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
)

// localDownstreamAuth strips any inbound Authorization header (preserving No Token Passthrough)
// and attaches local dev subject headers without requiring any external backend.
type localDownstreamAuth struct{}

func (localDownstreamAuth) Apply(_ context.Context, req *http.Request, _ pack.Connector, principal *auth.Principal) error {
	req.Header.Del("Authorization")
	if principal != nil {
		if principal.Sub != "" {
			req.Header.Set(auth.HeaderActAsUser, principal.Sub)
		}
		if principal.SiteID != "" {
			req.Header.Set(auth.HeaderSiteID, principal.SiteID)
		}
	}
	return nil
}

func main() {
	os.Exit(RunCLI(os.Args[1:], os.Stdout, os.Stderr))
}

// RunCLI executes the zero-backend local fde-cli sidecar and returns a process exit code.
func RunCLI(args []string, stdout, stderr io.Writer) int {
	if stdout == nil {
		stdout = io.Discard
	}
	if stderr == nil {
		stderr = io.Discard
	}
	if len(args) == 0 {
		printUsage(stderr)
		return 2
	}

	switch args[0] {
	case "validate":
		return runValidate(args[1:], stdout, stderr)
	case "eval-cel":
		return runEvalCEL(args[1:], stdout, stderr)
	case "run-pipeline":
		return runPipeline(args[1:], stdout, stderr)
	case "package":
		return runPackage(args[1:], stdout, stderr)
	case "live-verify":
		return runLiveVerifyCLI(args[1:], stdout, stderr)
	case "-h", "--help", "help":
		printUsage(stdout)
		return 0
	default:
		fmt.Fprintf(stderr, "fde-cli: unknown subcommand %q\n", args[0])
		printUsage(stderr)
		return 2
	}
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, "Usage: fde-cli <command> [arguments]")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Commands (zero-backend local sidecar for FDE Studio):")
	fmt.Fprintln(w, "  validate <packDir> [--draft] [--format json|text]")
	fmt.Fprintln(w, "  eval-cel --expr <expr> [--data <json>] [--kind any|bool|string]")
	fmt.Fprintln(w, "  run-pipeline <packDir> <capabilityId> [--input <json>] [--override-file <path>] [--perms <json>] [--save] [--allow-prod-readonly] [--trace]")
	fmt.Fprintln(w, "  package <packDir> --out <tar.gz> [--widget-dist-dir <dir>]")
	fmt.Fprintln(w, "  live-verify --env <dev|staging> --allowed-test-hosts <csv> --method <HTTP> --url <url> [--kind query|mutation] [--body <json>] [--readback-url <url>] [--expect-keys <csv>]")
}

// reorderFlags moves flags ahead of positional arguments so standard Go flag.FlagSet
// parses flags regardless of whether they appear before or after positional arguments.
func reorderFlags(args []string, boolFlags map[string]bool) []string {
	var flags []string
	var positionals []string

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			positionals = append(positionals, args[i+1:]...)
			break
		}
		if strings.HasPrefix(arg, "-") && len(arg) > 1 {
			flags = append(flags, arg)
			if strings.Contains(arg, "=") {
				continue
			}
			name := strings.TrimLeft(arg, "-")
			if !boolFlags[name] && i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
		} else {
			positionals = append(positionals, arg)
		}
	}
	return append(flags, positionals...)
}
