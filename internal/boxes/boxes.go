package boxes

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"strconv"
	"strings"
)

const (
	TemplateVMID = 9200

	PoolName = "errata-boxes"
)

const (
	DefaultTarget = 3

	DefaultBurst = 8

	DefaultCeiling = 12
)

const (
	EnvURL = "ERRATA_PVE_URL"

	EnvTokenID     = "ERRATA_PVE_TOKEN_ID"
	EnvTokenSecret = "ERRATA_PVE_TOKEN_SECRET"
	EnvNode        = "ERRATA_PVE_NODE"

	EnvInsecure = "ERRATA_PVE_INSECURE"

	EnvHome = "ERRATA_BOX_HOME"

	EnvTarget = "ERRATA_BOX_POOL"

	EnvBridgeBin = "ERRATA_BOX_BRIDGE_BIN"

	// EnvPrefix and EnvVMIDs set the names a server mints and the VMIDs it
	// mints in, as "<first>-<last>". EnvCeiling caps its live boxes.
	EnvPrefix  = "ERRATA_BOX_PREFIX"
	EnvVMIDs   = "ERRATA_BOX_VMIDS"
	EnvCeiling = "ERRATA_BOX_CEILING"
)

const DefaultBridgeBin = "out/errata"

func BridgeBin() string {
	if named := strings.TrimSpace(os.Getenv(EnvBridgeBin)); named != "" {
		return named
	}
	return DefaultBridgeBin
}

type Config struct {
	URL         string
	TokenID     string
	TokenSecret string
	Node        string

	Insecure bool

	Home string

	Target int

	Ceiling int

	// Names is zero on a server that sets neither EnvPrefix nor EnvVMIDs,
	// which then mints under DefaultNames.
	Names Names

	Net Network
}

func ConfigFromEnv() (Config, bool, error) {
	secret := strings.TrimSpace(os.Getenv(EnvTokenSecret))
	if secret == "" {
		return Config{}, false, nil
	}
	cfg := Config{
		URL:         strings.TrimRight(strings.TrimSpace(os.Getenv(EnvURL)), "/"),
		TokenID:     strings.TrimSpace(os.Getenv(EnvTokenID)),
		TokenSecret: secret,
		Node:        strings.TrimSpace(os.Getenv(EnvNode)),
		Insecure:    truthy(os.Getenv(EnvInsecure)),
		Home:        strings.TrimRight(strings.TrimSpace(os.Getenv(EnvHome)), "/"),
	}
	if cfg.TokenID == "" {
		cfg.TokenID = "errata@pve!boxes"
	}
	if cfg.Node == "" {
		cfg.Node = "proxmox"
	}
	if raw := strings.TrimSpace(os.Getenv(EnvTarget)); raw != "" {
		target, err := strconv.Atoi(raw)
		if err != nil || target < 0 {
			return Config{}, false, fmt.Errorf("%s=%q is not a number of boxes", EnvTarget, raw)
		}
		cfg.Target = target
	}
	if raw := strings.TrimSpace(os.Getenv(EnvCeiling)); raw != "" {
		ceiling, err := strconv.Atoi(raw)
		if err != nil || ceiling < 1 {
			return Config{}, false, fmt.Errorf("%s=%q is not a number of boxes", EnvCeiling, raw)
		}
		cfg.Ceiling = ceiling
	}
	names, err := NamesFromEnv()
	if err != nil {
		return Config{}, false, err
	}
	cfg.Names = names
	if cfg.URL == "" {
		return Config{}, false, fmt.Errorf("%s is set, so %s has to say which host", EnvTokenSecret, EnvURL)
	}

	if cfg.Home == "" {
		return Config{}, false, fmt.Errorf("%s is set, so %s has to say where a box announces itself",
			EnvTokenSecret, EnvHome)
	}
	if _, _, err := homeAddress(cfg.Home); err != nil {
		return Config{}, false, fmt.Errorf("%s: %w", EnvHome, err)
	}
	if cfg.Net, err = NetworkFromEnv(); err != nil {
		return Config{}, false, err
	}
	if cfg.Home, err = OnNetwork(cfg.Home, cfg.Net); err != nil {
		return Config{}, false, fmt.Errorf("%s: %w", EnvHome, err)
	}
	return cfg, true, nil
}

func truthy(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

const NonceBytes = 6

func NewNonce() (string, error) {
	buf := make([]byte, NonceBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

const ExecTokenBytes = 16

func NewExecToken() (string, error) {
	buf := make([]byte, ExecTokenBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

// Names is the name prefix and the VMID range a server mints in. A box is
// named <Prefix><vmid>-<nonce>. A server reads and sweeps only the VMs whose
// name has its prefix and whose VMID is in its range.
type Names struct {
	Prefix      string
	First, Last int
}

// DefaultNames are the live server's. The prompt gate's lanes mint in
// 9400–9449 under errata-gate- (scripts/trial-gate.sh).
var DefaultNames = Names{Prefix: "errata-box-", First: 9300, Last: 9399}

// A name is the box's hostname, which is at most 63 characters.
const maxPrefix = 40

func NamesFromEnv() (Names, error) {
	prefix := strings.TrimSpace(os.Getenv(EnvPrefix))
	vmids := strings.TrimSpace(os.Getenv(EnvVMIDs))
	if prefix == "" && vmids == "" {
		return Names{}, nil
	}
	names := DefaultNames
	if prefix != "" {
		names.Prefix = prefix
	}
	if vmids != "" {
		first, last, err := ParseVMIDs(vmids)
		if err != nil {
			return Names{}, fmt.Errorf("%s: %w", EnvVMIDs, err)
		}
		names.First, names.Last = first, last
	}
	if err := names.Check(); err != nil {
		return Names{}, err
	}
	return names, nil
}

// ParseVMIDs reads "<first>-<last>".
func ParseVMIDs(raw string) (int, int, error) {
	low, high, found := strings.Cut(strings.TrimSpace(raw), "-")
	first, errFirst := strconv.Atoi(low)
	last, errLast := strconv.Atoi(high)
	if !found || errFirst != nil || errLast != nil {
		return 0, 0, fmt.Errorf("%q is not a range of VMIDs such as 9400-9449", raw)
	}
	return first, last, nil
}

func (n Names) Check() error {
	if n.First < 100 || n.Last < n.First {
		return fmt.Errorf("%d-%d is not a range of VMIDs", n.First, n.Last)
	}
	if n.First <= TemplateVMID && TemplateVMID <= n.Last {
		return fmt.Errorf("%d-%d holds the template, %d", n.First, n.Last, TemplateVMID)
	}
	if len(n.Prefix) > maxPrefix || !strings.HasSuffix(n.Prefix, "-") ||
		strings.HasPrefix(n.Prefix, "-") {
		return fmt.Errorf("%q is not a name prefix: it has at most %d characters and ends in -",
			n.Prefix, maxPrefix)
	}
	for _, r := range n.Prefix {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
			return fmt.Errorf("%q is not a name prefix: a hostname has only a-z, 0-9 and -",
				n.Prefix)
		}
	}
	return nil
}

func (n Names) orDefault() Names {
	if n.Prefix == "" {
		return DefaultNames
	}
	return n
}

func (n Names) Name(vmid int, nonce string) string {
	return fmt.Sprintf("%s%d-%s", n.orDefault().Prefix, vmid, nonce)
}

// Split reads a name back into its VMID and nonce. It is false for a name this
// server would not have minted.
func (n Names) Split(name string) (int, string, bool) {
	n = n.orDefault()
	rest, found := strings.CutPrefix(strings.TrimSpace(name), n.Prefix)
	if !found {
		return 0, "", false
	}
	digits, nonce, found := strings.Cut(rest, "-")
	if !found || nonce == "" {
		return 0, "", false
	}
	vmid, err := strconv.Atoi(digits)
	if err != nil || vmid < n.First || vmid > n.Last {
		return 0, "", false
	}
	return vmid, nonce, true
}

// Holds is true for a VM whose name has the prefix and whose VMID is in the
// range.
func (n Names) Holds(member Member) bool {
	n = n.orDefault()
	return strings.HasPrefix(member.Name, n.Prefix) &&
		member.VMID >= n.First && member.VMID <= n.Last
}

func (n Names) overlaps(other Names) bool {
	n, other = n.orDefault(), other.orDefault()
	prefixed := strings.HasPrefix(n.Prefix, other.Prefix) || strings.HasPrefix(other.Prefix, n.Prefix)
	return prefixed && n.First <= other.Last && other.First <= n.Last
}
