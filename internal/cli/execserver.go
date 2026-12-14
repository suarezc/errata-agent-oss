package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"

	"errata-agent/internal/execd"
)

const ExecServerCommand = "exec-server"

const execTokenVar = "ERRATA_EXEC_TOKEN"

func execServer(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("errata "+ExecServerCommand, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	port := fs.Int("port", execd.DefaultPort, "the port to listen on")
	tokenFile := fs.String("token-file", "", "a file holding this box's exec token")
	work := fs.String("work", execd.Workspace, "the directory commands run in")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			writeExecServerHelp(out, fs)
			return nil
		}
		return &misuse{fmt.Sprintf("errata %s: %v", ExecServerCommand, err)}
	}
	token, err := execToken(*tokenFile)
	if err != nil {
		return err
	}
	daemon := &execd.Daemon{Token: token, Root: *work}
	handler, err := daemon.Handler()
	if err != nil {
		return &misuse{err.Error()}
	}

	address := net.JoinHostPort("", strconv.Itoa(*port))
	fmt.Fprintf(out, "errata %s listening on %s, running commands in %s\n",
		ExecServerCommand, address, *work)
	if err := http.ListenAndServe(address, handler); err != nil {
		return &unreachable{fmt.Sprintf("the exec server stopped: %v", err)}
	}
	return nil
}

func execToken(file string) (string, error) {
	if strings.TrimSpace(file) != "" {
		raw, err := os.ReadFile(file)
		if err != nil {
			return "", &misuse{fmt.Sprintf("the token file %s could not be read: %v", file, err)}
		}
		if token := strings.TrimSpace(string(raw)); token != "" {
			return token, nil
		}
		return "", &misuse{"the token file " + file + " is empty"}
	}
	if token := strings.TrimSpace(os.Getenv(execTokenVar)); token != "" {
		return token, nil
	}
	return "", &misuse{fmt.Sprintf("there is no exec token: no --token-file was given and %s "+
		"is empty", execTokenVar)}
}

func writeExecServerHelp(out io.Writer, fs *flag.FlagSet) {
	fmt.Fprintf(out, "errata %s — run the exec server on this box.\n\n", ExecServerCommand)
	fmt.Fprintln(out, execServerAbout)
	fmt.Fprintf(out, "\nUsage: errata %s [--port <n>] [--token-file <path>]\n\n", ExecServerCommand)
	fmt.Fprintln(out, "Flags:")
	writeLines(out, flagLines(fs))
}

const execServerAbout = `This is the box's own daemon, started by the boot unit after the box has
announced itself to its server. It takes the exec token that announcement
answered with and serves two calls to whoever holds that token: run a command
in the workspace, and write a file into it.

It is the operator's command and not the agent's. A shell reaching this box is
already talking through one of these.`
