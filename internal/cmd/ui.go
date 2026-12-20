package cmd

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"

	"github.com/anthropics/cx/internal/config"
	cxcontext "github.com/anthropics/cx/internal/context"
	"github.com/anthropics/cx/internal/mcp"
	"github.com/anthropics/cx/internal/output"
	"github.com/anthropics/cx/internal/scan"
	"github.com/anthropics/cx/internal/store"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

func terminal(cmd *cobra.Command) bool {
	in, iok := cmd.InOrStdin().(*os.File)
	out, ook := cmd.OutOrStdout().(*os.File)
	return iok && ook && term.IsTerminal(int(in.Fd())) && term.IsTerminal(int(out.Fd()))
}

type prompt struct {
	root    string
	out     io.Writer
	read    *bufio.Scanner
	actions []output.Action
	last    map[string]any
	more    int
}

func runUI(cmd *cobra.Command) error {
	root, err := config.IndexRoot(".")
	if err != nil {
		return err
	}
	p := &prompt{root: root, out: cmd.OutOrStdout(), read: bufio.NewScanner(cmd.InOrStdin())}
	p.read.Buffer(nil, 1024*1024)
	fmt.Fprintf(p.out, "\n  CORTEX  /  %s     %s\n", Version, safeLine(root))
	p.menu()
	for {
		fmt.Fprint(p.out, "\ncx > ")
		if !p.read.Scan() {
			return p.read.Err()
		}
		line := strings.TrimSpace(p.read.Text())
		switch strings.ToLower(line) {
		case "q", "quit", "exit", "/quit":
			return nil
		case "", "?", "help", "/help", "back", "b", "0", "cx":
			p.menu()
			continue
		}
		if err := p.dispatch(line); err != nil {
			fmt.Fprintln(p.out, "  !", safeLine(err.Error()))
			fmt.Fprintln(p.out, "  0 menu   q quit")
		}
	}
}

func safeLine(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
}

func (p *prompt) menu() {
	p.actions = nil
	p.last = nil
	p.more = 0
	if exists, err := store.HasIndex(filepath.Join(p.root, config.ConfigDirName)); err != nil {
		fmt.Fprintln(p.out, err)
	} else if !exists {
		fmt.Fprintln(p.out, "  No index yet. Choose 5 to scan this project.")
	}
	fmt.Fprintln(p.out, `
  Describe a task, e.g. fix session recovery
  1  Task           2  File or symbol      3  Find a name
  4  Review edits   5  Scan / refresh      6  Resume from tag
  7  Check impact   8  Command line        q  Quit

  Type a number, /find Login, /for auth.go or any cx command.
  Save with cx "<task>" --remember and return with cx --resume.
  Use 0 to return to this menu.`)
}

func (p *prompt) dispatch(line string) error {
	if strings.HasPrefix(line, "cx ") {
		return p.command(line[3:])
	}
	if n, err := strconv.Atoi(line); err == nil {
		if len(p.actions) > 0 {
			if n < 1 || n > len(p.actions) {
				return fmt.Errorf("choose a listed action or 0 for the menu")
			}
			return p.call(p.actions[n-1])
		}
		if n < 1 || n > 8 {
			return fmt.Errorf("choose 1 to 8")
		}
		if n == 4 {
			return p.dispatch("/diff")
		}
		if n == 5 {
			return p.dispatch("/refresh")
		}
		if n == 8 {
			fmt.Fprintln(p.out, "  cx find Login   |   cx check auth.go   |   cx --help")
		}
		fmt.Fprint(p.out, "  ", []string{"", "Task", "File or symbol", "Name", "", "", "Scan revision or tag", "File path", "cx"}[n], " > ")
		if !p.read.Scan() {
			return p.read.Err()
		}
		value := strings.TrimSpace(p.read.Text())
		if value == "" || value == "0" || value == "back" {
			p.menu()
			return nil
		}
		if n == 8 {
			return p.command(strings.TrimPrefix(value, "cx "))
		}
		line = []string{"", "/task ", "/for ", "/find ", "", "", "/since ", "/safe "}[n] + value
	}
	verb, arg := "/task", line
	if strings.HasPrefix(line, "/") {
		verb, arg, _ = strings.Cut(line, " ")
		arg = strings.TrimSpace(arg)
	}
	a := output.Action{Tool: "cx_context", Args: map[string]any{"compact": true, "budget": float64(900), "max_bytes": float64(1800)}}
	switch verb {
	case "/more":
		if p.more == 0 || p.last == nil {
			return fmt.Errorf("no more results")
		}
		a.Args = p.last
		a.Args["offset"] = float64(p.more)
	case "/refresh", "/scan":
		fmt.Fprintln(p.out, "  Checking project files...")
		report, err := scan.Refresh(nil, p.root, "", scan.Options{})
		if err != nil {
			return err
		}
		p.actions = nil
		p.last = nil
		p.more = 0
		fmt.Fprintf(p.out, "  %s in %d ms   %d files processed   %d skipped   +%d ~%d -%d symbols\n  Describe a task or type 0 for the menu.\n", report.Status, report.DurationMS, report.Files, report.Skipped, report.Added, report.Updated, report.Archived)
		return nil
	case "/diff":
	case "/task", "/for", "/since", "/find", "/safe", "/show", "/trace":
		if arg == "" {
			return fmt.Errorf("%s needs a value", verb)
		}
		key := map[string]string{"/task": "smart", "/for": "target", "/since": "since", "/find": "pattern", "/safe": "target", "/show": "name", "/trace": "from"}[verb]
		if verb != "/task" && verb != "/for" && verb != "/since" {
			a.Tool = "cx_" + verb[1:]
			a.Args = map[string]any{}
		}
		a.Args[key] = arg
		if verb == "/find" {
			a.Args["limit"] = float64(5)
		}
		if verb == "/trace" {
			a.Args["mode"] = "callers"
		}
	default:
		return fmt.Errorf("use /task, /for, /find, /diff, /refresh, /since, /safe, /show, /trace or /more")
	}
	return p.call(a)
}

// Each turn releases the database lock before waiting for more input.
func (p *prompt) call(a output.Action) error {
	srv, err := mcp.New(mcp.Config{Tools: mcp.AllTools})
	if err != nil {
		return err
	}
	defer srv.Close()
	result, err := srv.CallTool(a.Tool, a.Args)
	if err != nil {
		return err
	}
	p.actions = nil
	p.more = 0
	if a.Tool == "cx_context" {
		var b cxcontext.Brief
		if err := json.Unmarshal([]byte(result), &b); err != nil {
			return err
		}
		p.last = a.Args
		p.more = b.NextOffset
		fmt.Fprintf(p.out, "\n  Index %s   %s\n", b.Freshness, b.Revision)
		if b.ChangedFiles > 0 {
			fmt.Fprintf(p.out, "  %d unscanned files. Review before /refresh.\n", b.ChangedFiles)
		}
		for _, c := range b.Worktree {
			fmt.Fprintf(p.out, "    %-10s %s\n", c.Status, safeLine(c.Path))
		}
		if b.Since != "" {
			fmt.Fprintln(p.out, "  Changes since", b.Since)
		}
		for _, c := range b.Changes {
			fmt.Fprintf(p.out, "    %-10s %s   %s\n", c.Kind, safeLine(c.Name), safeLine(c.Location))
			if c.Signature != "" {
				fmt.Fprintln(p.out, "    ", safeLine(c.Previous), "->", safeLine(c.Signature))
			}
			for _, v := range c.Callers {
				fmt.Fprintln(p.out, "    caller", safeLine(v))
			}
			for _, v := range c.Tests {
				fmt.Fprintln(p.out, "    test", safeLine(v))
			}
		}
		for _, m := range b.Matches {
			fmt.Fprintf(p.out, "  %-24s %s   %s (%s)\n", safeLine(m.Name), safeLine(m.Location), safeLine(m.Reason), safeLine(m.Confidence))
		}
		for _, n := range b.Notes {
			fmt.Fprintf(p.out, "    user note [%s] %s (%s)\n", safeLine(n.Status), safeLine(n.Text), safeLine(strings.Join(n.Files, ", ")))
		}
		if len(b.Path) > 0 {
			fmt.Fprintln(p.out, "    static calls", safeLine(strings.Join(b.Path, " -> ")))
		}
		if b.TestBasis != "" {
			fmt.Fprintln(p.out, "    test evidence", safeLine(b.TestBasis))
		}
		for _, dependent := range b.Dependents {
			fmt.Fprintln(p.out, "    depends on this", safeLine(dependent))
		}
		for _, c := range b.Companions {
			fmt.Fprintf(p.out, "    changed together in %d scans  %s\n", c.Scans, safeLine(c.File))
		}
		for _, test := range b.Tests {
			fmt.Fprintln(p.out, "    test", safeLine(test))
		}
		for _, w := range b.Warnings {
			fmt.Fprintln(p.out, "  !", safeLine(w))
		}
		if p.more > 0 {
			fmt.Fprintf(p.out, "  /more for %d more results\n", b.Omitted)
		}
		if b.Excluded > 0 {
			fmt.Fprintf(p.out, "  %d excluded by budget. Use cx --budget with a larger value.\n", b.Excluded)
		}
		p.actions = b.Next
	} else {
		var follow struct{ Next []output.Action }
		if err := json.Unmarshal([]byte(result), &follow); err != nil {
			return err
		}
		p.actions = follow.Next
		if a.Tool == "cx_find" {
			var found struct {
				Results []struct{ Name, Location, Type string }
			}
			if err := json.Unmarshal([]byte(result), &found); err != nil {
				return err
			}
			if len(found.Results) == 0 {
				fmt.Fprintln(p.out, "  No names matched. Try a shorter fragment.")
			}
			for _, r := range found.Results {
				fmt.Fprintf(p.out, "  %-22s %-11s %s\n", safeLine(r.Name), safeLine(r.Type), safeLine(r.Location))
			}
		} else {
			var obj map[string]any
			if err := json.Unmarshal([]byte(result), &obj); err != nil {
				return err
			}
			delete(obj, "next")
			pretty, err := json.MarshalIndent(obj, "  ", "  ")
			if err != nil {
				return err
			}
			fmt.Fprintf(p.out, "  %s\n", pretty)
		}
	}
	labels := map[string]string{"cx_show": "Inspect", "cx_trace": "Callers", "cx_safe": "Impact", "cx_find": "Find"}
	for i, next := range p.actions {
		label := labels[next.Tool]
		if label == "" {
			label = next.Tool
		}
		fmt.Fprintf(p.out, "  %d %s", i+1, label)
		if value, ok := next.Args["name"].(string); ok && a.Tool == "cx_find" {
			fmt.Fprint(p.out, " ", safeLine(value))
		}
	}
	fmt.Fprintln(p.out, "  0 Menu   q Quit")
	return nil
}

// Run only this exact executable, with an argument vector. No shell,
// variable expansion or PATH lookup, including on Windows.
func (p *prompt) command(line string) error {
	args, err := commandArgs(line)
	if err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, args...)
	cmd.Stdout, cmd.Stderr = p.out, p.out
	p.actions = nil
	p.last = nil
	p.more = 0
	return cmd.Run()
}

func commandArgs(line string) ([]string, error) {
	var args []string
	var word strings.Builder
	var quote rune
	started := false
	flush := func() {
		if started {
			args = append(args, word.String())
			word.Reset()
			started = false
		}
	}
	for _, r := range line {
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote == 0 && (r == '"' || r == '\''):
			quote = r
			started = true
		case quote == 0 && unicode.IsSpace(r):
			flush()
		default:
			word.WriteRune(r)
			started = true
		}
	}
	if quote != 0 {
		return nil, fmt.Errorf("unclosed quote")
	}
	flush()
	return args, nil
}
