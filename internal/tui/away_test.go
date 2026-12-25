package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type fakeDNS struct{ names, hosts map[string]string }

func look(m map[string]string, k string) ([]string, error) {
	if v, ok := m[k]; ok {
		return []string{v}, nil
	}
	return nil, errors.New("not found")
}

func (f fakeDNS) LookupAddr(_ context.Context, a string) ([]string, error) { return look(f.names, a) }
func (f fakeDNS) LookupHost(_ context.Context, h string) ([]string, error) { return look(f.hosts, h) }

func TestFindName(t *testing.T) {
	const other, ts, name = "100.70.0.1", "100.64.1.2", "my-pc.tail1234.ts.net"
	hosts := map[string]string{name: ts}
	for what, c := range map[string]struct {
		dns  fakeDNS
		want away
	}{
		"prefers Tailscale":  {fakeDNS{map[string]string{other: "cust.isp.example.", ts: name + "."}, hosts}, away{ts, name}},
		"no MagicDNS":        {fakeDNS{}, away{ip: other}},
		"someone else's":     {fakeDNS{map[string]string{other: "cust.isp.example."}, nil}, away{ip: other}},
		"name leads nowhere": {fakeDNS{map[string]string{ts: name + "."}, nil}, away{ip: other}},
	} {
		if got := findName(c.dns, []string{other, ts})().(awayMsg).away; got != c.want {
			t.Errorf("%s: got %+v", what, got)
		}
	}
	if findName(fakeDNS{}, nil) != nil {
		t.Error("looked for a name without an address")
	}
}

func TestAwayLines(t *testing.T) {
	m := phone(t)
	st := m.states["shaolin"]
	st.Port = 25566
	m.states["shaolin"] = st
	show := func() string { return ansi.Strip(m.View().Content) }

	if out := show(); !strings.Contains(out, "with Tailscale") || !strings.Contains(out, "100.64.123.123:25566") {
		t.Error("address only:\n" + out)
	}
	const name = "gaming-pc.pixel-mushroom.ts.net"
	m.Update(awayMsg{away{"100.64.123.123", name}})
	out := show()
	t.Log("\n" + out)
	joined := strings.NewReplacer("\n", "", " ", "").Replace(out)
	if !strings.Contains(joined, name+":25566") || !strings.Contains(out, "100.64.123.123:25566") || strings.Contains(out, "…:") {
		t.Error("cut an address short:\n" + out)
	}
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	if out := show(); !strings.Contains(out, "  "+name+":25566\n") {
		t.Error("wide:\n" + out)
	}
	m.away = away{}
	if !strings.Contains(show(), "needs Tailscale") {
		t.Error("doesn't mention Tailscale without it")
	}
}
