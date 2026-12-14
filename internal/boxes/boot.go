package boxes

import (
	_ "embed"
	"strings"
)

//go:embed ready.sh
var readyScript string

const (
	ReadyMark      = "@ERRATA_READY@"
	BridgeMark     = "@ERRATA_BRIDGE@"
	NetGatewayMark = "@ERRATA_NET_GATEWAY@"
	NetServerMark  = "@ERRATA_NET_SERVER@"
)

const (
	ReadyPath  = "/boxes/ready"
	BridgePath = "/boxes/bridge"
)

// BootScript renders ready.sh. home is the server on DHCP. A box whose default
// gateway is the network's gateway reaches its server at the network's server
// address instead. An empty gateway or server takes the default.
func BootScript(home string, network Network) string {
	home = strings.TrimRight(home, "/")
	if network.Gateway == "" {
		network.Gateway = DefaultNetGateway
	}
	if network.Server == "" {
		network.Server = DefaultNetServer
	}
	return strings.NewReplacer(
		ReadyMark, home+ReadyPath,
		BridgeMark, home+BridgePath,
		NetGatewayMark, network.Gateway,
		NetServerMark, network.Server,
	).Replace(readyScript)
}

const BootUnit = `[Unit]
Description=Announce this box to its server and serve its shell
After=cloud-init.service network-online.target
Wants=network-online.target

[Service]
Type=exec
ExecStart=/usr/local/sbin/errata-box-ready
Restart=on-failure
RestartSec=5

[Install]
WantedBy=multi-user.target
`
