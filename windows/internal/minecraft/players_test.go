package minecraft

import (
	"slices"
	"testing"
)

func TestOnlinePlayers(t *testing.T) {
	h := New()
	if _, known := h.OnlinePlayers(); known {
		t.Fatal("no server can report players")
	}
	run := &session{}
	h.current = run
	lines := &serverOutput{
		listing: run.listed, ready: func() {},
		player: run.present,
	}
	want := func(names ...string) {
		t.Helper()
		got, known := h.OnlinePlayers()
		if !known || !slices.Equal(got, names) {
			t.Fatal(got, known, "want", names)
		}
	}
	h.status.State = "starting"
	if _, known := h.OnlinePlayers(); known {
		t.Fatal("a starting server reported players")
	}
	lines.Write([]byte("[20:00:00] [Server thread/INFO]: Early joined the game\n[20:01:00] [Server thread/INFO]: Done (2.0s)! For help\n"))
	h.status.State = "running"
	want()

	for _, fake := range []string{
		"[20:03:00] [Server thread/INFO]: <Alex> Sam_1 joined the game\n",
		"[20:03:00] [Server thread/INFO]: [Not Secure] <Alex> Sam_1 joined the game\n",
		"[20:03:00] [Server thread/INFO]: <Alex> [20:03:00] [Server thread/INFO]: Sam_1 joined the game\n",
		"[20:03:00] [Server thread/INFO]: [Server] Sam_1 joined the game\n",
		"[20:03:00] [Server thread/INFO]: * Alex Sam_1 joined the game\n",
		"[20:03:00] [Server thread/INFO]: Sam_1 joined the game today\n",
		"[20:03:00] [User Authenticator #1/INFO]: UUID of player Sam_1 is 0\n",
	} {
		lines.Write([]byte(fake))
		want()
	}

	lines.Write([]byte("[20:03:10] [Server thread/INFO]: Sam[/127.0.0.1:4000] logged in with entity id 123 at (0, 64, 0)\n[20:03:11] [Server thread/INFO]: [Red] Sam joined the game\n"))
	want("Sam")
	lines.Write([]byte("[20:03:12] [Server thread/INFO]: <Alex> Sam lost connection: bye\n"))
	want("Sam")
	lines.Write([]byte("[20:03:13] [Server thread/INFO]: Sam lost connection: Disconnected\n[20:03:14] [Server thread/INFO]: [Red] Sam left the game\n"))
	want()

	// Split writes, Windows line endings and the Forge log format.
	lines.Write([]byte("[20:04:00] [Server thread/INFO]: Sam_1 joi"))
	want()
	lines.Write([]byte("ned the game\r\n[12Nov2026 20:04:01.123] [Server thread/INFO] [net.minecraft.server.MinecraftServer/]: Alex joined the game\n"))
	want("Alex", "Sam_1")
	lines.Write([]byte("[20:05:00] [Server thread/INFO]: SAM_1 left the game\n"))
	want("Alex")
	lines.Write([]byte("[20:05:01] [Server thread/INFO]: System chat: New_1 (formerly known as Old_1) joined the game\n"))
	want("Alex", "New_1")

	lines.Write([]byte("[20:05:02] [Server thread/INFO]: <Alex> [Server thread/INFO]: There are 0 of a max of 6 players online: \n"))
	want("Alex", "New_1")
	lines.Write([]byte("[12Nov2026 20:05:03.123] [Server thread/INFO] [net.minecraft.server.MinecraftServer/]: There are 0 of a max of 6 players online: \r\n"))
	want()
	lines.Write([]byte("[20:05:04] [Server thread/INFO]: Alex joined the game\n"))
	want("Alex")

	// An empty count corrects a leave that was never seen.
	lines.Write([]byte("[20:06:00] [Server thread/INFO]: There are 0 of a max of 6 players online: \n"))
	want()

	lines.Write([]byte("[20:07:00] [Server thread/INFO]: Sam_1 joined the game\n"))
	report := func(text string) {
		lines.Write([]byte("[20:07:01] [Server thread/INFO]: System chat: There are " + text + "\n"))
	}
	report("1 of a max of 8 players online: Alex")
	want("Alex")
	for _, bad := range []string{"2 of a max of 8 players online: Alex", "0 of a max of 8 players online: Alex", "2 of a max of 8 players online: Sam, SAM", "1 of a max of 8 players online: [Blue] Sam"} {
		report(bad)
		if _, known := h.OnlinePlayers(); known || !run.emptySince.IsZero() {
			t.Fatal("accepted bad list", bad)
		}
	}
	report("2 of a max of 8 players online: Sam, Alex")
	want("Alex", "Sam")
	run.stopping = true
	if _, known := h.OnlinePlayers(); known {
		t.Fatal("a stopping server reported players")
	}
	h.current = &session{}
	want() // nobody carries over to the next run
}
