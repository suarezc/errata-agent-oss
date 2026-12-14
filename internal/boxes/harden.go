package boxes

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"errata-agent/internal/execd"
)

// Rule is one line of a box's Proxmox VM firewall. VM rules are enforced only
// while the datacenter firewall is on and the NIC has firewall=1 (docs/RUNBOOK.md).
type Rule struct {
	Type    string `json:"type"`
	Action  string `json:"action"`
	Proto   string `json:"proto"`
	Source  string `json:"source"`
	Dest    string `json:"dest"`
	DPort   string `json:"dport"`
	Comment string `json:"comment"`
}

// With these options the VM firewall drops all traffic but DHCP and the rules.
// Replies to allowed connections pass, because pve-firewall accepts ESTABLISHED,RELATED.
var FirewallOptions = url.Values{
	"enable":     {"1"},
	"dhcp":       {"1"},
	"policy_in":  {"DROP"},
	"policy_out": {"DROP"},
}

// A box has two flows: out to the server's port (announce, bridge download, the
// errata CLI), and in from the server to the exec daemon.
func Rules(home string) ([]Rule, error) {
	ip, port, err := homeAddress(home)
	if err != nil {
		return nil, err
	}
	return []Rule{
		{Type: "out", Action: "ACCEPT", Proto: "tcp", Dest: ip, DPort: port,
			Comment: "errata: the box reaches its server"},
		{Type: "in", Action: "ACCEPT", Proto: "tcp", Source: ip,
			DPort:   strconv.Itoa(execd.DefaultPort),
			Comment: "errata: the server reaches the exec daemon"},
	}, nil
}

func homeAddress(home string) (string, string, error) {
	parsed, err := url.Parse(strings.TrimSpace(home))
	if err != nil || parsed.Hostname() == "" {
		return "", "", fmt.Errorf("%q is not an http address", home)
	}
	ip := net.ParseIP(parsed.Hostname())
	if ip == nil {
		return "", "", fmt.Errorf("%q names its host by name; the box firewall needs an IP address",
			home)
	}
	port := parsed.Port()
	if port == "" {
		port = "80"
		if parsed.Scheme == "https" {
			port = "443"
		}
	}
	return ip.String(), port, nil
}

// Each write in Harden is idempotent, so a second run on the same box changes nothing.
func (c *Client) Harden(ctx context.Context, vmid int) error {
	rules, err := Rules(c.Config.Home)
	if err != nil {
		return err
	}
	config, err := c.VMConfig(ctx, vmid)
	if err != nil {
		return err
	}
	change := url.Values{}
	if config["onboot"] != "1" {
		change.Set("onboot", "1")
	}
	if net0 := config["net0"]; net0 == "" {
		return fmt.Errorf("box %d has no net0 to put behind the firewall", vmid)
	} else if !hasOption(net0, "firewall", "1") {
		change.Set("net0", withOption(net0, "firewall", "1"))
	}
	if len(change) > 0 {
		if _, err := c.call(ctx, http.MethodPut, c.vmPath(vmid, "/config"), change); err != nil {
			return fmt.Errorf("box %d config: %w", vmid, err)
		}
	}
	if _, err := c.call(ctx, http.MethodPut, c.vmPath(vmid, "/firewall/options"),
		FirewallOptions); err != nil {
		return fmt.Errorf("box %d firewall options: %w", vmid, err)
	}
	have, err := c.FirewallRules(ctx, vmid)
	if err != nil {
		return err
	}
	for _, rule := range rules {
		if holds(have, rule) {
			continue
		}
		form := url.Values{
			"type": {rule.Type}, "action": {rule.Action}, "proto": {rule.Proto},
			"dport": {rule.DPort}, "comment": {rule.Comment}, "enable": {"1"},
		}
		if rule.Source != "" {
			form.Set("source", rule.Source)
		}
		if rule.Dest != "" {
			form.Set("dest", rule.Dest)
		}
		if _, err := c.call(ctx, http.MethodPost, c.vmPath(vmid, "/firewall/rules"), form); err != nil {
			return fmt.Errorf("box %d firewall rule: %w", vmid, err)
		}
	}
	return nil
}

func (c *Client) VMConfig(ctx context.Context, vmid int) (map[string]string, error) {
	body, err := c.call(ctx, http.MethodGet, c.vmPath(vmid, "/config"), nil)
	if err != nil {
		return nil, err
	}
	var answer struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(body, &answer); err != nil {
		return nil, err
	}
	config := map[string]string{}
	for key, value := range answer.Data {
		config[key] = fmt.Sprint(value)
	}
	return config, nil
}

func (c *Client) FirewallRules(ctx context.Context, vmid int) ([]Rule, error) {
	body, err := c.call(ctx, http.MethodGet, c.vmPath(vmid, "/firewall/rules"), nil)
	if err != nil {
		return nil, err
	}
	var answer struct {
		Data []struct {
			Rule
			Enable any `json:"enable"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &answer); err != nil {
		return nil, err
	}
	rules := []Rule{}
	for _, row := range answer.Data {
		if fmt.Sprint(row.Enable) == "1" {
			rules = append(rules, row.Rule)
		}
	}
	return rules, nil
}

func (c *Client) vmPath(vmid int, rest string) string {
	return fmt.Sprintf("/nodes/%s/qemu/%d%s", c.node(), vmid, rest)
}

func holds(have []Rule, want Rule) bool {
	for _, rule := range have {
		if strings.EqualFold(rule.Type, want.Type) && strings.EqualFold(rule.Action, want.Action) &&
			strings.EqualFold(rule.Proto, want.Proto) && rule.Source == want.Source &&
			rule.Dest == want.Dest && rule.DPort == want.DPort {
			return true
		}
	}
	return false
}

func hasOption(device, key, value string) bool {
	for _, part := range strings.Split(device, ",") {
		if strings.TrimSpace(part) == key+"="+value {
			return true
		}
	}
	return false
}

func withOption(device, key, value string) string {
	parts := []string{}
	for _, part := range strings.Split(device, ",") {
		if name, _, _ := strings.Cut(strings.TrimSpace(part), "="); name == key {
			continue
		}
		parts = append(parts, part)
	}
	return strings.Join(append(parts, key+"="+value), ",")
}
