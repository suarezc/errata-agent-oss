package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"sort"
	"strings"
)

const (
	exitOK        = 0
	exitRefused   = 1
	exitUsage     = 2
	exitUnreached = 3
)

const (
	urlVar   = "ERRATA_SERVER_URL"
	tokenVar = "ERRATA_SERVER_TOKEN"
)

type refusal struct{ message string }

func (r *refusal) Error() string { return r.message }

type misuse struct{ message string }

func (m *misuse) Error() string { return m.message }

type unreachable struct{ message string }

func (u *unreachable) Error() string { return u.message }

type family struct {
	name  string
	line  string
	about string
	verbs []verb
}

type verb struct {
	name  string
	line  string
	usage string
	about string

	// args is how many arguments the verb takes: 0 for none, anyArgs for any number.
	args int

	bind func(fs *flag.FlagSet) func(*env) error
}

const anyArgs = -1

type env struct {
	bridge *bridge
	out    io.Writer
	json   bool
	args   []string
}

func families() []family {
	return []family{serverFamily(), transcriptsFamily(), filesFamily()}
}

func Main(args []string, out, errOut io.Writer) int {
	err := run(args, out)
	var refused *refusal
	var bad *misuse
	var gone *unreachable
	switch {
	case err == nil:
		return exitOK
	case errors.As(err, &refused):
		fmt.Fprintln(errOut, refused.message)
		return exitRefused
	case errors.As(err, &bad):
		fmt.Fprintln(errOut, "errata: "+bad.message)
		return exitUsage
	case errors.As(err, &gone):
		fmt.Fprintln(errOut, "errata: "+gone.message)
		return exitUnreached
	default:
		fmt.Fprintln(errOut, "errata: "+err.Error())
		return exitUnreached
	}
}

func run(args []string, out io.Writer) error {
	if len(args) == 0 || isHelp(args[0]) {
		writeRootHelp(out)
		return nil
	}

	if args[0] == ExecServerCommand {
		return execServer(args[1:], out)
	}
	fam, ok := findFamily(args[0])
	if !ok {
		return &misuse{fmt.Sprintf("there is no %q family. Families: %s",
			args[0], familyNames())}
	}
	rest := args[1:]
	if len(rest) == 0 || isHelp(rest[0]) {
		writeFamilyHelp(out, fam)
		return nil
	}
	vb, ok := findVerb(fam, rest[0])
	if !ok {
		return &misuse{fmt.Sprintf("%s has no %q verb. Verbs: %s",
			fam.name, rest[0], verbNames(fam))}
	}
	name := "errata " + fam.name + " " + vb.name
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	call := vb.bind(fs)
	asJSON := fs.Bool("json", false, "print JSON for jq instead of lines for a person")
	var given []string
	for left := rest[1:]; ; {
		if err := fs.Parse(left); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				writeVerbHelp(out, fam, vb, fs)
				return nil
			}
			return &misuse{fmt.Sprintf("%s: %v", name, err)}
		}
		if fs.NArg() == 0 {
			break
		}
		given = append(given, fs.Arg(0))
		left = fs.Args()[1:]
	}
	switch {
	case vb.args == 0 && len(given) > 0:
		return &misuse{fmt.Sprintf("%s takes flags, not arguments, and was given %q",
			name, given[0])}
	case vb.args > 0 && len(given) != vb.args:
		return &misuse{fmt.Sprintf("%s takes %d argument(s) and was given %d. Usage: %s",
			name, vb.args, len(given), vb.usage)}
	}
	br, err := newBridge()
	if err != nil {
		return err
	}
	return call(&env{bridge: br, out: out, json: *asJSON, args: given})
}

func isHelp(arg string) bool {
	return arg == "help" || arg == "-h" || arg == "--help" || arg == "-help"
}

func findFamily(name string) (family, bool) {
	for _, fam := range families() {
		if fam.name == name {
			return fam, true
		}
	}
	return family{}, false
}

func findVerb(fam family, name string) (verb, bool) {
	for _, vb := range fam.verbs {
		if vb.name == name {
			return vb, true
		}
	}
	return verb{}, false
}

func familyNames() string {
	var names []string
	for _, fam := range families() {
		names = append(names, fam.name)
	}
	return strings.Join(names, ", ")
}

func verbNames(fam family) string {
	var names []string
	for _, vb := range fam.verbs {
		names = append(names, vb.name)
	}
	return strings.Join(names, ", ")
}

const rootAbout = `errata — the bridge from this box to the agent's server.

Everything this box does beyond its own filesystem goes through this one
binary. Capability is namespaced inside it: errata <family> <verb> --flags.
A new capability becomes a new family here, never a second binary to find.`

const rootHow = `Read "errata <family> --help" for what a family is for, and
"errata <family> <verb> --help" for one verb. A contract says what the verb is
for and when to reach for it. Read the contract before the first call of a run.

Every verb takes --json. Without it a verb prints lines for a person to read;
with it a verb prints JSON for jq.

Every call stands alone, and nothing is kept between calls. A call names what it
is about: a step, a task or a file.`

const rootEnvironment = `The server is named by the environment. The server sets both for each bash
command it runs on this box:
  ERRATA_SERVER_URL     the server's address, for example http://10.0.0.5:3839
  ERRATA_SERVER_TOKEN   a token that works while that command runs`

const rootExits = `Exit codes:
  0  the call worked
  1  the call was refused, by the server or by a check on this box, and the
     reason is printed
  2  the command line is wrong, or the environment names no server
  3  the server could not be reached, or its answer could not be read`

func writeRootHelp(out io.Writer) {
	fmt.Fprintln(out, rootAbout)
	fmt.Fprintln(out)
	fmt.Fprintln(out, "Families:")
	writeLines(out, familyLines())
	fmt.Fprintln(out)
	fmt.Fprintln(out, rootHow)
	fmt.Fprintln(out)
	fmt.Fprintln(out, rootEnvironment)
	fmt.Fprintln(out)
	fmt.Fprintln(out, rootExits)
}

func writeFamilyHelp(out io.Writer, fam family) {
	fmt.Fprintf(out, "errata %s — %s\n\n", fam.name, fam.line)
	fmt.Fprintln(out, fam.about)
	fmt.Fprintln(out)
	fmt.Fprintln(out, "Verbs:")
	writeLines(out, verbLines(fam))
	fmt.Fprintf(out, "\nRead \"errata %s <verb> --help\" for one verb.\n", fam.name)
}

func writeVerbHelp(out io.Writer, fam family, vb verb, fs *flag.FlagSet) {
	fmt.Fprintf(out, "errata %s %s — %s\n\n", fam.name, vb.name, vb.line)
	fmt.Fprintln(out, vb.about)
	fmt.Fprintf(out, "\nUsage: %s\n\n", vb.usage)
	fmt.Fprintln(out, "Flags:")
	writeLines(out, flagLines(fs))
}

func familyLines() [][2]string {
	var lines [][2]string
	for _, fam := range families() {
		lines = append(lines, [2]string{fam.name, fam.line})
	}
	return lines
}

func verbLines(fam family) [][2]string {
	var lines [][2]string
	for _, vb := range fam.verbs {
		lines = append(lines, [2]string{vb.name, vb.line})
	}
	return lines
}

func flagLines(fs *flag.FlagSet) [][2]string {
	var lines [][2]string
	fs.VisitAll(func(f *flag.Flag) {
		label := "--" + f.Name
		kind, usage := flag.UnquoteUsage(f)
		if kind != "" {
			label += " <" + kind + ">"
		}
		lines = append(lines, [2]string{label, usage})
	})
	sort.Slice(lines, func(i, j int) bool { return lines[i][0] < lines[j][0] })
	return lines
}

func writeLines(out io.Writer, lines [][2]string) {
	width := 0
	for _, line := range lines {
		if len(line[0]) > width {
			width = len(line[0])
		}
	}
	for _, line := range lines {
		fmt.Fprintf(out, "  %-*s  %s\n", width, line[0], line[1])
	}
}
