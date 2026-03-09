package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/jaehoonseo/codex-symphony-orchestrator/internal/compat/legacy"
	"github.com/jaehoonseo/codex-symphony-orchestrator/internal/config"
	"github.com/jaehoonseo/codex-symphony-orchestrator/internal/observability"
	"github.com/jaehoonseo/codex-symphony-orchestrator/internal/orchestrator"
)

func main() {
	logger := observability.NewLogger(os.Stderr)
	if err := run(os.Args[1:], logger); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string, logger *observability.Logger) error {
	if len(args) == 0 {
		return usageError()
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	switch args[0] {
	case "validate":
		return runValidate(args[1:])
	case "team":
		return runTeam(ctx, args[1:], logger)
	case "queue":
		return runQueue(ctx, args[1:], logger)
	case "legacy":
		return runLegacy(args[1:])
	default:
		return usageError()
	}
}

func runValidate(args []string) error {
	fs := flag.NewFlagSet("validate", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "emit normalized config as JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: orchestrator validate [--json] <WORKFLOW.md>")
	}

	cfg, err := config.Load(fs.Arg(0))
	if err != nil {
		return err
	}
	if *asJSON {
		return printJSON(cfg)
	}

	fmt.Printf("workflow: %s\n", cfg.Document.Path)
	fmt.Printf("tracker.kind: %s\n", cfg.Tracker.Kind)
	fmt.Printf("workspace.root: %s\n", cfg.Workspace.Root)
	fmt.Printf("codex.command: %s\n", cfg.Codex.Command)
	return nil
}

func runTeam(ctx context.Context, args []string, logger *observability.Logger) error {
	if len(args) == 0 || args[0] != "run" {
		return fmt.Errorf("usage: orchestrator team run --workflow <WORKFLOW.md> --issue-file <issue.json|issue.md> [--json]")
	}
	fs := flag.NewFlagSet("team run", flag.ContinueOnError)
	workflowPath := fs.String("workflow", "", "path to WORKFLOW.md")
	issueFile := fs.String("issue-file", "", "path to issue file")
	asJSON := fs.Bool("json", false, "emit JSON output")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if *workflowPath == "" || *issueFile == "" {
		return fmt.Errorf("usage: orchestrator team run --workflow <WORKFLOW.md> --issue-file <issue.json|issue.md> [--json]")
	}

	output, err := orchestrator.RunTeam(ctx, *workflowPath, *issueFile, logger)
	if *asJSON {
		if printErr := printJSON(output); printErr != nil {
			return printErr
		}
	} else {
		fmt.Printf("issue: %s\n", output.Issue.Identifier)
		fmt.Printf("workspace: %s\n", output.Workspace)
		fmt.Printf("run_dir: %s\n", output.Artifacts.RunDir)
		if output.Result != nil {
			fmt.Printf("status: %s\n", output.Result.Status)
		}
		if output.Error != "" {
			fmt.Printf("error: %s\n", output.Error)
		}
	}
	return err
}

func runQueue(ctx context.Context, args []string, logger *observability.Logger) error {
	if len(args) == 0 || args[0] != "run" {
		return fmt.Errorf("usage: orchestrator queue run --workflow <WORKFLOW.md> [--max-polls N] [--json]")
	}
	fs := flag.NewFlagSet("queue run", flag.ContinueOnError)
	workflowPath := fs.String("workflow", "", "path to WORKFLOW.md")
	maxPolls := fs.Int("max-polls", 0, "stop after N polling cycles")
	asJSON := fs.Bool("json", false, "emit JSON output")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if *workflowPath == "" {
		return fmt.Errorf("usage: orchestrator queue run --workflow <WORKFLOW.md> [--max-polls N] [--json]")
	}

	service := orchestrator.NewQueueService(*workflowPath, logger)
	output, err := service.Run(ctx, *maxPolls)
	if *asJSON {
		if printErr := printJSON(output); printErr != nil {
			return printErr
		}
	} else {
		fmt.Printf("workflow: %s\n", output.WorkflowPath)
		fmt.Printf("state: %s\n", output.StatePath)
		fmt.Printf("snapshot: %s\n", output.SnapshotPath)
		fmt.Printf("poll_count: %d\n", output.PollCount)
		fmt.Printf("dispatch_count: %d\n", output.DispatchCount)
		fmt.Printf("running_count: %d\n", output.RunningCount)
	}
	if errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}

func runLegacy(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: orchestrator legacy import-spec --spec <file> --out <dir> | orchestrator legacy import-queue --config <file> --out <dir>")
	}

	switch args[0] {
	case "import-spec":
		fs := flag.NewFlagSet("legacy import-spec", flag.ContinueOnError)
		specPath := fs.String("spec", "", "path to legacy team spec JSON")
		outDir := fs.String("out", "", "output directory")
		asJSON := fs.Bool("json", false, "emit JSON output")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if *specPath == "" || *outDir == "" {
			return fmt.Errorf("usage: orchestrator legacy import-spec --spec <file> --out <dir> [--json]")
		}
		result, err := legacy.ImportSpec(*specPath, *outDir)
		if err != nil {
			return err
		}
		if *asJSON {
			return printJSON(result)
		}
		fmt.Printf("workflow: %s\nissue: %s\nmigration: %s\n", result.WorkflowPath, result.IssuePath, result.MigrationPath)
		for _, warning := range result.Warnings {
			fmt.Printf("warning: %s\n", warning)
		}
		return nil
	case "import-queue":
		fs := flag.NewFlagSet("legacy import-queue", flag.ContinueOnError)
		configPath := fs.String("config", "", "path to legacy queue config JSON")
		outDir := fs.String("out", "", "output directory")
		asJSON := fs.Bool("json", false, "emit JSON output")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if *configPath == "" || *outDir == "" {
			return fmt.Errorf("usage: orchestrator legacy import-queue --config <file> --out <dir> [--json]")
		}
		result, err := legacy.ImportQueue(*configPath, *outDir)
		if err != nil {
			return err
		}
		if *asJSON {
			return printJSON(result)
		}
		fmt.Printf("workflow: %s\nmigration: %s\n", result.WorkflowPath, result.MigrationPath)
		for _, warning := range result.Warnings {
			fmt.Printf("warning: %s\n", warning)
		}
		return nil
	default:
		return fmt.Errorf("usage: orchestrator legacy import-spec --spec <file> --out <dir> | orchestrator legacy import-queue --config <file> --out <dir>")
	}
}

func usageError() error {
	return fmt.Errorf("usage:\n  orchestrator validate <WORKFLOW.md>\n  orchestrator team run --workflow <WORKFLOW.md> --issue-file <issue.json|issue.md>\n  orchestrator queue run --workflow <WORKFLOW.md>\n  orchestrator legacy import-spec --spec <file> --out <dir>\n  orchestrator legacy import-queue --config <file> --out <dir>")
}

func printJSON(value any) error {
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}
