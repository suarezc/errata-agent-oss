package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"errata-agent/internal/boxes"
)

const gateBoxesUsage = `usage: errata-agent trial gate-boxes --prefix <name prefix> --vmids <first>-<last>

Stops and destroys every VM in the Proxmox pool whose name starts with the
prefix and whose VMID is in the range, and prints how many it destroyed and
their VMIDs. scripts/trial-gate.sh runs it when a lane ends and before and
after a run. It refuses a prefix and range that could hold a live box.

The host and the token come from the ERRATA_PVE_* and ERRATA_BOX_HOME
environment, the same as a server's. It exits 0 only when the pool holds none
of those VMs. A destroy the host refuses is tried again for up to three
minutes, and then it exits 1.
`

func gateBoxesCommand(args []string) error {
	flags := flag.NewFlagSet("trial gate-boxes", flag.ContinueOnError)
	flags.Usage = func() { fmt.Fprint(os.Stderr, gateBoxesUsage) }
	prefix := flags.String("prefix", "", "")
	vmids := flags.String("vmids", "", "")
	if err := flags.Parse(args); err != nil {
		return err
	}
	first, last, err := boxes.ParseVMIDs(*vmids)
	if err != nil {
		flags.Usage()
		return err
	}
	names := boxes.Names{Prefix: strings.TrimSpace(*prefix), First: first, Last: last}
	cfg, minting, err := boxes.ConfigFromEnv()
	if err != nil {
		return err
	}
	if !minting {
		return fmt.Errorf("%s is unset, so there is no Proxmox host to ask", boxes.EnvTokenSecret)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	destroyed, err := boxes.NewClient(cfg).DestroyHeld(ctx, names)
	ids := []string{}
	for _, member := range destroyed {
		ids = append(ids, strconv.Itoa(member.VMID))
	}
	line := fmt.Sprintf("%d destroyed", len(destroyed))
	if len(ids) > 0 {
		line += ": " + strings.Join(ids, " ")
	}
	fmt.Println(line)
	return err
}
