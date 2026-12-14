package boxes

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
)

// With EnvNet=fixed a box is cloned onto EnvNetBridge with an address its VMID
// names, and reaches its server at EnvNetServer. Unset or dhcp, a box keeps the
// template's bridge and takes a DHCP lease.
const (
	EnvNet        = "ERRATA_BOX_NET"
	EnvNetBridge  = "ERRATA_BOX_NET_BRIDGE"
	EnvNetGateway = "ERRATA_BOX_NET_GATEWAY"
	EnvNetServer  = "ERRATA_BOX_NET_SERVER"
)

const (
	DefaultNetBridge  = "vmbr1"
	DefaultNetGateway = "10.99.0.1"
	DefaultNetServer  = "10.99.0.2"
)

// Network is the box network. The zero Network is DHCP on the template's bridge.
type Network struct {
	Bridge  string
	Gateway string
	Server  string
}

func (n Network) Fixed() bool { return n.Bridge != "" }

func NetworkFromEnv() (Network, error) {
	switch mode := strings.ToLower(strings.TrimSpace(os.Getenv(EnvNet))); mode {
	case "", "dhcp":
		return Network{}, nil
	case "fixed":
	default:
		return Network{}, fmt.Errorf("%s=%q is neither dhcp nor fixed", EnvNet, mode)
	}
	network := Network{
		Bridge:  setting(EnvNetBridge, DefaultNetBridge),
		Gateway: setting(EnvNetGateway, DefaultNetGateway),
		Server:  setting(EnvNetServer, DefaultNetServer),
	}
	if err := network.Check(); err != nil {
		return Network{}, err
	}
	return network, nil
}

func setting(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}

// Check requires an IPv4 gateway and server in one /16, because Address puts
// every box in the gateway's /16.
func (n Network) Check() error {
	if n.Bridge == "" || strings.ContainsAny(n.Bridge, ",= ") {
		return fmt.Errorf("%s=%q is not a bridge name", EnvNetBridge, n.Bridge)
	}
	gateway, server := net.ParseIP(n.Gateway).To4(), net.ParseIP(n.Server).To4()
	if gateway == nil {
		return fmt.Errorf("%s=%q is not an IPv4 address", EnvNetGateway, n.Gateway)
	}
	if server == nil {
		return fmt.Errorf("%s=%q is not an IPv4 address", EnvNetServer, n.Server)
	}
	if gateway[0] != server[0] || gateway[1] != server[1] || gateway.Equal(server) {
		return fmt.Errorf("%s %s and %s %s are not two addresses in one /16",
			EnvNetGateway, n.Gateway, EnvNetServer, n.Server)
	}
	return nil
}

// Address is the box's address with its prefix: the gateway's first two
// octets, then vmid>>8 and vmid&255.
func (n Network) Address(vmid int) (string, error) {
	gateway := net.ParseIP(n.Gateway).To4()
	if gateway == nil {
		return "", fmt.Errorf("%q is not an IPv4 address", n.Gateway)
	}
	if vmid < 1 || vmid >= 0xffff {
		return "", fmt.Errorf("VMID %d has no address in a /16", vmid)
	}
	address := net.IPv4(gateway[0], gateway[1], byte(vmid>>8), byte(vmid&0xff)).String()
	if address == n.Gateway || address == n.Server {
		return "", fmt.Errorf("VMID %d names %s, which the gateway or the server holds", vmid, address)
	}
	return address + "/16", nil
}

// IPConfig is the cloud-init ipconfig0 value for the box.
func (n Network) IPConfig(vmid int) (string, error) {
	address, err := n.Address(vmid)
	if err != nil {
		return "", err
	}
	return "ip=" + address + ",gw=" + n.Gateway, nil
}

// OnNetwork returns home with its host replaced by the server's address on the
// box network. The port stays.
func OnNetwork(home string, network Network) (string, error) {
	if !network.Fixed() {
		return home, nil
	}
	parsed, err := url.Parse(strings.TrimSpace(home))
	if err != nil || parsed.Hostname() == "" {
		return "", fmt.Errorf("%q is not an http address", home)
	}
	port := parsed.Port()
	parsed.Host = network.Server
	if port != "" {
		parsed.Host = net.JoinHostPort(network.Server, port)
	}
	return strings.TrimRight(parsed.String(), "/"), nil
}

// Place writes net0's bridge and ipconfig0 for a box on the fixed network. On
// DHCP it writes nothing. Mint calls it once, before the box first starts.
func (c *Client) Place(ctx context.Context, vmid int) error {
	network := c.Config.Net
	if !network.Fixed() {
		return nil
	}
	ipconfig, err := network.IPConfig(vmid)
	if err != nil {
		return err
	}
	config, err := c.VMConfig(ctx, vmid)
	if err != nil {
		return err
	}
	net0 := config["net0"]
	if net0 == "" {
		return fmt.Errorf("box %d has no net0 to put on %s", vmid, network.Bridge)
	}
	change := url.Values{}
	if !hasOption(net0, "bridge", network.Bridge) {
		change.Set("net0", withOption(net0, "bridge", network.Bridge))
	}
	if config["ipconfig0"] != ipconfig {
		change.Set("ipconfig0", ipconfig)
	}
	if len(change) == 0 {
		return nil
	}
	if _, err := c.call(ctx, http.MethodPut, c.vmPath(vmid, "/config"), change); err != nil {
		return fmt.Errorf("box %d network: %w", vmid, err)
	}
	return nil
}
