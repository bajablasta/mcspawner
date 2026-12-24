package supervisor

import "testing"

func TestApply(t *testing.T) {
	st := State{Phase: Starting}
	pre := "[12:00:00] [Server thread/INFO]: "
	st.apply(pre + "<Bob> Done (1s)! For help")
	if st.Phase != Starting {
		t.Fatal("chat marked the server ready")
	}
	st.apply(pre + `Done (3.210s)! For help, type "help"`)
	if st.Phase != Running {
		t.Fatal("not running")
	}
	st.apply(pre + "Alice joined the game")
	st.apply(pre + "Alice joined the game")
	st.apply(pre + "<Alice> Bob joined the game")
	st.apply(pre + "[Not Secure] <Alice> Bob joined the game")
	st.apply(pre + "* Alice Bob joined the game")
	if len(st.Players) != 1 {
		t.Fatalf("players = %v", st.Players)
	}
	st.apply(pre + "<Alice> Alice left the game")
	if len(st.Players) != 1 {
		t.Fatal("chat removed a player")
	}
	st.apply(pre + "Alice left the game")
	if len(st.Players) != 0 {
		t.Fatalf("players = %v", st.Players)
	}
}

// Minecraft 26.4 labels its own messages "System chat".
func TestSystemChatPrefix(t *testing.T) {
	pre := "[12:00:00] [Server thread/INFO]: "
	st := State{Phase: Running}
	st.apply(pre + "System chat: Alice joined the game")
	st.apply(pre + "<Bob> System chat: Mallory joined the game")
	if len(st.Players) != 1 {
		t.Fatalf("players = %v", st.Players)
	}
	st.apply(pre + "System chat: Alice left the game")
	if len(st.Players) != 0 {
		t.Fatalf("players = %v", st.Players)
	}
	if !savedRe.MatchString(pre+"System chat: Saved the game") || savedRe.MatchString(pre+"<Bob> Saved the game") {
		t.Fatal("save message not recognized properly")
	}
}

func TestClean(t *testing.T) {
	if got := clean("a\x1b[31mb\x1b[0m\x07c\r"); got != "abc" {
		t.Fatalf("%q", got)
	}
}
