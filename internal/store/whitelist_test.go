package store

import "testing"

func TestWhitelist(t *testing.T) {
	s := Store{Root: t.TempDir()}
	s.CreateWorld("W", "1.21")
	me, bob := Player{"id-me", "me"}, Player{"id-bob", "bob"}
	// Adding a friend before the first start must not lock the owner out.
	if err := s.Allow("W", me, bob); err != nil {
		t.Fatal(err)
	}
	s.Allow("W", me, bob)
	if err := s.Prepare("W", Config{EULAAccepted: true, Owner: me}); err != nil {
		t.Fatal(err)
	}
	list, _ := s.Whitelist("W", me)
	if len(list) != 2 || !Listed(list, me) || !Listed(list, bob) {
		t.Fatalf("%v", list)
	}
	s.Disallow("W", me, Player{UUID: "ID-BOB"})
	if list, _ = s.Whitelist("W", me); len(list) != 1 || !Listed(list, me) {
		t.Fatalf("%v", list)
	}
}
