package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/cfj1996/flowlang"
)

func runFmt(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("fmt", flag.ContinueOnError)
	fs.SetOutput(stderr)
	writeInPlace := fs.Bool("w", false, "write formatted output back to file")
	checkOnly := fs.Bool("check", false, "exit 1 if any file is not formatted")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	if fs.NArg() == 0 || (fs.NArg() == 1 && fs.Arg(0) == "-") {
		raw, err := io.ReadAll(stdin)
		if err != nil {
			fmt.Fprintf(stderr, "read stdin: %v\n", err)
			return 1
		}
		formatted := flowlang.FormatSource(string(raw))
		if *checkOnly {
			if formatted != string(raw) {
				return 1
			}
			return 0
		}
		_, _ = io.WriteString(stdout, formatted)
		return 0
	}

	exitCode := 0
	for _, path := range fs.Args() {
		raw, err := os.ReadFile(path)
		if err != nil {
			fmt.Fprintf(stderr, "read %s: %v\n", path, err)
			return 1
		}
		orig := string(raw)
		formatted := flowlang.FormatSource(orig)
		if *checkOnly {
			if formatted != orig {
				fmt.Fprintln(stdout, path)
				exitCode = 1
			}
			continue
		}
		if *writeInPlace {
			if formatted != orig {
				if err := os.WriteFile(path, []byte(formatted), 0o600); err != nil {
					fmt.Fprintf(stderr, "write %s: %v\n", path, err)
					return 1
				}
			}
			continue
		}
		_, _ = io.WriteString(stdout, formatted)
	}
	return exitCode
}

func runImport(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("import", flag.ContinueOnError)
	fs.SetOutput(stderr)
	formatFlag := fs.String("format", "", "input format: openapi, har, or curl")
	moduleFlag := fs.String("module", "", "target FlowLang .api module/connector name")
	outFlag := fs.String("out", "", "optional output .api file path")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if strings.TrimSpace(*formatFlag) == "" {
		fmt.Fprintln(stderr, "import requires --format (openapi|har|curl)")
		return 2
	}

	var raw []byte
	var err error
	defaultMod := "imported"
	if fs.NArg() == 0 || fs.Arg(0) == "-" {
		raw, err = io.ReadAll(stdin)
	} else {
		inPath := fs.Arg(0)
		base := filepath.Base(inPath)
		defaultMod = strings.TrimSuffix(base, filepath.Ext(base))
		raw, err = os.ReadFile(inPath)
	}
	if err != nil {
		fmt.Fprintf(stderr, "read import input: %v\n", err)
		return 1
	}

	mod := strings.TrimSpace(*moduleFlag)
	if mod == "" {
		mod = defaultMod
	}
	apiSrc, err := flowlang.TranspileToAPI(*formatFlag, string(raw), mod)
	if err != nil {
		fmt.Fprintf(stderr, "import failed: %v\n", err)
		return 1
	}
	if strings.TrimSpace(*outFlag) != "" {
		if err := os.WriteFile(*outFlag, []byte(apiSrc), 0o600); err != nil {
			fmt.Fprintf(stderr, "write %s: %v\n", *outFlag, err)
			return 1
		}
		return 0
	}
	_, _ = io.WriteString(stdout, apiSrc)
	return 0
}
