package tui

import (
	"context"
	"net"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// away is how other devices reach this computer through Tailscale.
type away struct {
	ip   string // empty without Tailscale
	name string // its MagicDNS name, if it has one
}

type awayMsg struct{ away }

// tailscaleIPs lists this computer's addresses in the range Tailscale uses.
// Some other VPNs and internet providers use it too.
func tailscaleIPs() []string {
	_, shared, _ := net.ParseCIDR("100.64.0.0/10")
	addrs, _ := net.InterfaceAddrs()
	var ips []string
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && shared.Contains(n.IP) {
			ips = append(ips, n.IP.String())
		}
	}
	return ips
}

// resolver is the part of net.Resolver that finding a name needs.
type resolver interface {
	LookupAddr(ctx context.Context, addr string) ([]string, error)
	LookupHost(ctx context.Context, host string) ([]string, error)
}

// findName looks for the address with a MagicDNS name, which also tells
// Tailscale apart from anything else in its range. Without one, the first
// address has to do.
func findName(r resolver, ips []string) tea.Cmd {
	if len(ips) == 0 {
		return nil
	}
	return func() tea.Msg {
		for _, ip := range ips {
			if name := magicName(r, ip); name != "" {
				return awayMsg{away{ip, name}}
			}
		}
		return awayMsg{away{ip: ips[0]}}
	}
}

func magicName(r resolver, ip string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	names, _ := r.LookupAddr(ctx, ip)
	for _, name := range names {
		name = strings.TrimSuffix(name, ".")
		if !strings.HasSuffix(name, ".ts.net") {
			continue
		}
		// Only show a name that really leads back here.
		if found, _ := r.LookupHost(ctx, name); slices.Contains(found, ip) {
			return name
		}
	}
	return ""
}

// awayLines shows the name and the address, each ready to copy into Minecraft.
func (m *model) awayLines(port string) string {
	if m.away.ip == "" {
		return dim.Render("Join away: needs Tailscale") + "\n"
	}
	out := dim.Render("Join away with Tailscale:") + "\n"
	for _, host := range []string{m.away.name, m.away.ip} {
		if host == "" {
			continue
		}
		line := "  " + host + port
		if lipgloss.Width(line) > m.inner() { // a phone: never cut an address short
			line = ansi.Hardwrap(host, m.inner(), false) + "\n" + port
			if lipgloss.Width(host+port) <= m.inner() || port == "" {
				line = ansi.Hardwrap(host+port, m.inner(), false)
			}
		}
		for l := range strings.SplitSeq(line, "\n") {
			out += accent.Render(l) + "\n"
		}
	}
	return out
}
