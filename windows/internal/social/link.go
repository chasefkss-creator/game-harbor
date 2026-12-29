package social

// Link states describe the relay path of one accepted invite. The server uses
// some of them as refusal reasons and in Invite.Link. The client adds what only
// it can see. They are codes, never text: the page owns the wording.
const (
	linkConnecting  = "connecting"
	linkWaiting     = "waiting" // this side is ready, the friend is not here yet
	linkReady       = "ready"   // both sides are paired
	linkBusy        = "busy"    // no relay place, for the service or this account
	linkMonth       = "month"   // monthly play limit, for the service or either account
	linkUnreachable = "unreachable"
	linkOffline     = "offline" // the host or its game cannot be reached
	linkEnded       = "ended"
	linkFailed      = "failed" // refused or dropped without a known reason
	linkDenied      = "denied" // anything an outsider may be told. On screen: a wrong certificate
)

// streamReply answers a stream request that set Request.Reasons. Without it the
// server sends a bare JSON boolean, which is all Preview 15 and older accept.
// An older server ignores Reasons and always sends the boolean.
type streamReply struct {
	OK     bool
	Reason string `json:",omitempty"`
}
