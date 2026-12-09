package nfs

// Property for fix 458c67a ("marked callback path down before queued recalls
// ran"): when a CB_RECALL fails, the callback path is marked down while that
// recall still holds its call lock, so every recall queued behind it sees the
// dead path and is never sent. The failed recall itself is sent once on the
// kept connection and once on the new one; a queued recall adds nothing.
//
// The domain is one to four delegated files, all recalled while the first
// callback is gated and every callback fails.

import (
	"fmt"
	"testing"
)

func TestCallbackDownBeforeQueuedRecallsProperty(t *testing.T) {
	for n := 1; n <= 4; n++ {
		t.Run(fmt.Sprintf("%d delegations", n), func(t *testing.T) {
			fs, srv, addr := v4delegServer(t, nil)
			holder, cb := v4holder(t, srv, addr, "holder")
			names := make([]string, n)
			ids := make([]v4StateID, n)
			for i := range names {
				names[i] = fmt.Sprintf("f%d", i)
				v4write(t, fs, names[i], "data")
				ids[i] = holder.mustDelegate("o", names[i])
			}

			gate := make(chan struct{})
			cb.gate.Store(&gate)
			cb.fail.Store(true)
			srv.Recall(fs.FileID(names[0]))
			v4wait(t, "the first CB_RECALL", func() bool { return cb.compounds.Load() == 1 })
			for _, name := range names[1:] {
				srv.Recall(fs.FileID(name))
			}
			close(gate)
			v4wait(t, "every delegation revoked", func() bool { return srv.v4.delegs.Load() == 0 })

			// The gated recall is the only one sent, and only its retry on a
			// fresh connection follows. A queued recall that took the lock
			// before cbDown was set would add a third.
			if got := cb.compounds.Load(); got != 2 {
				t.Fatalf("%d CB_COMPOUNDs, want 2", got)
			}
			for i, name := range names {
				if s, _ := holder.readWith(name, ids[i]); s != stBadStateID {
					t.Fatalf("READ of %s with the revoked delegation: status %d", name, s)
				}
			}
		})
	}
}
