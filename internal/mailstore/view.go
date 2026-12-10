package mailstore

import (
	"context"
	"sort"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"

	"burrow/internal/db"
)

// View is one IMAP session's view of a selected folder.
//
// The structure follows go-imap's imapmemserver (MIT licence), backed by the
// database and blob files instead of memory.
type View struct {
	m         *Mailstore
	fs        *folderState
	Info      FolderInfo
	tracker   *imapserver.SessionTracker
	searchRes imap.UIDSet
	ReadOnly  bool
}

// Open selects a folder for a session.
func (m *Mailstore) Open(ctx context.Context, f *FolderInfo, readOnly bool) (*View, *imap.SelectData, error) {
	fs := m.state(f.ID)
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if fs.deleted {
		return nil, nil, ErrNoFolder
	}
	if err := m.load(ctx, fs); err != nil {
		return nil, nil, err
	}
	fs.refs++
	v := &View{m: m, fs: fs, Info: *f, tracker: fs.tracker.NewSession(), ReadOnly: readOnly}

	// Current UIDNEXT may be ahead of the snapshot passed in.
	var uidNext int64
	if err := m.DB.QueryRow(ctx, "SELECT uid_next FROM folders WHERE id = ?", f.ID).Scan(&uidNext); err == nil {
		v.Info.UIDNext = imap.UID(uidNext)
	}

	flagsSeen := map[string]imap.Flag{}
	for _, f := range []imap.Flag{imap.FlagSeen, imap.FlagAnswered, imap.FlagFlagged, imap.FlagDeleted, imap.FlagDraft} {
		flagsSeen[flagKey(f)] = f
	}
	var firstUnseen uint32
	for i, msg := range fs.msgs {
		for _, f := range msg.flags {
			flagsSeen[flagKey(f)] = f
		}
		if firstUnseen == 0 && !msg.flags.has(imap.FlagSeen) {
			firstUnseen = uint32(i) + 1
		}
	}
	var flags []imap.Flag
	for _, f := range flagsSeen {
		flags = append(flags, f)
	}
	sort.Slice(flags, func(i, j int) bool { return flags[i] < flags[j] })
	perm := append(append([]imap.Flag{}, flags...), imap.FlagWildcard)
	if readOnly {
		perm = nil
	}
	return v, &imap.SelectData{
		Flags:             flags,
		PermanentFlags:    perm,
		NumMessages:       uint32(len(fs.msgs)),
		FirstUnseenSeqNum: firstUnseen,
		UIDNext:           v.Info.UIDNext,
		UIDValidity:       f.UIDValidity,
	}, nil
}

// Close releases the view.
func (v *View) Close() {
	v.fs.mu.Lock()
	defer v.fs.mu.Unlock()
	v.tracker.Close()
	v.fs.refs--
	if v.fs.refs <= 0 {
		v.fs.refs = 0
		v.fs.loaded = false
		v.fs.msgs = nil
		v.fs.tracker = nil
	}
}

// Poll writes pending updates.
func (v *View) Poll(w *imapserver.UpdateWriter, allowExpunge bool) error {
	return v.tracker.Poll(w, allowExpunge)
}

// Idle writes updates until stop is closed.
func (v *View) Idle(w *imapserver.UpdateWriter, stop <-chan struct{}) error {
	return v.tracker.Idle(w, stop)
}

type match struct {
	seq  uint32 // client view
	real uint32 // server view
	msg  msgMeta
}

// matchLocked returns the messages in numSet. fs.mu must be held.
func (v *View) matchLocked(numSet imap.NumSet) []match {
	numSet = v.staticNumSet(numSet)
	var out []match
	for i, msg := range v.fs.msgs {
		real := uint32(i) + 1
		seq := v.tracker.EncodeSeqNum(real)
		var ok bool
		switch ns := numSet.(type) {
		case imap.SeqSet:
			ok = seq != 0 && ns.Contains(seq)
		case imap.UIDSet:
			ok = ns.Contains(msg.uid)
		}
		if ok {
			out = append(out, match{seq: seq, real: real, msg: *msg})
		}
	}
	return out
}

func (v *View) staticNumSet(numSet imap.NumSet) imap.NumSet {
	if imap.IsSearchRes(numSet) {
		return v.searchRes
	}
	switch ns := numSet.(type) {
	case imap.SeqSet:
		max := uint32(len(v.fs.msgs))
		out := make(imap.SeqSet, len(ns))
		copy(out, ns)
		for i := range out {
			staticNumRange(&out[i].Start, &out[i].Stop, max)
		}
		return out
	case imap.UIDSet:
		var max uint32
		if n := len(v.fs.msgs); n > 0 {
			max = uint32(v.fs.msgs[n-1].uid)
		}
		out := make(imap.UIDSet, len(ns))
		copy(out, ns)
		for i := range out {
			staticNumRange((*uint32)(&out[i].Start), (*uint32)(&out[i].Stop), max)
		}
		return out
	}
	return numSet
}

func staticNumRange(start, stop *uint32, max uint32) {
	dyn := false
	if *start == 0 {
		*start = max
		dyn = true
	}
	if *stop == 0 {
		*stop = max
		dyn = true
	}
	if dyn && *start > *stop {
		*start, *stop = *stop, *start
	}
}

// setFlagsLocked persists new flags for matched messages. fs.mu must be held.
func (v *View) setFlagsLocked(ctx context.Context, changes []match, source *imapserver.SessionTracker) error {
	if len(changes) == 0 {
		return nil
	}
	err := v.m.DB.InTx(ctx, func(tx *db.Tx) error {
		for _, c := range changes {
			if _, err := tx.Exec(ctx, "UPDATE messages SET flags = ? WHERE id = ?", c.msg.flags.String(), c.msg.id); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, c := range changes {
		live := v.fs.msgs[c.real-1]
		live.flags = c.msg.flags
		v.fs.tracker.QueueMessageFlags(c.real, live.uid, live.flags.list(), source)
	}
	return nil
}

// Fetch writes FETCH responses.
func (v *View) Fetch(w *imapserver.FetchWriter, numSet imap.NumSet, options *imap.FetchOptions) error {
	ctx := context.Background()
	markSeen := false
	if !v.ReadOnly {
		for _, bs := range options.BodySection {
			if !bs.Peek {
				markSeen = true
			}
		}
		for _, bs := range options.BinarySection {
			if !bs.Peek {
				markSeen = true
			}
		}
	}

	v.fs.mu.Lock()
	matches := v.matchLocked(numSet)
	var changes []match
	flagsChanged := map[uint32]bool{}
	if markSeen {
		for i := range matches {
			if !matches[i].msg.flags.has(imap.FlagSeen) {
				matches[i].msg.flags = matches[i].msg.flags.add(imap.FlagSeen)
				changes = append(changes, matches[i])
				flagsChanged[matches[i].real] = true
			}
		}
		if err := v.setFlagsLocked(ctx, changes, v.tracker); err != nil {
			v.fs.mu.Unlock()
			return err
		}
	}
	v.fs.mu.Unlock()

	for _, mt := range matches {
		rw := w.CreateMessage(mt.seq)
		opts := options
		if flagsChanged[mt.real] && !options.Flags {
			o := *options
			o.Flags = true
			opts = &o
		}
		if err := v.m.writeMessage(rw, &mt.msg, opts); err != nil {
			return err
		}
	}
	return nil
}

// Store changes flags.
func (v *View) Store(w *imapserver.FetchWriter, numSet imap.NumSet, flags *imap.StoreFlags, options *imap.StoreOptions) error {
	if v.ReadOnly {
		return &imap.Error{Type: imap.StatusResponseTypeNo, Text: "Mailbox is read-only"}
	}
	ctx := context.Background()
	v.fs.mu.Lock()
	matches := v.matchLocked(numSet)
	var changes []match
	for i := range matches {
		nf := matches[i].msg.flags.apply(flags.Op, flags.Flags)
		if !nf.equal(matches[i].msg.flags) {
			matches[i].msg.flags = nf
			changes = append(changes, matches[i])
		}
	}
	err := v.setFlagsLocked(ctx, changes, v.tracker)
	v.fs.mu.Unlock()
	if err != nil {
		return err
	}
	if flags.Silent {
		return nil
	}
	for _, mt := range matches {
		rw := w.CreateMessage(mt.seq)
		rw.WriteUID(mt.msg.uid)
		rw.WriteFlags(mt.msg.flags.list())
		if err := rw.Close(); err != nil {
			return err
		}
	}
	return nil
}

// Expunge permanently removes messages flagged \Deleted.
func (v *View) Expunge(uids *imap.UIDSet) error {
	if v.ReadOnly {
		return &imap.Error{Type: imap.StatusResponseTypeNo, Text: "Mailbox is read-only"}
	}
	v.fs.mu.Lock()
	var doomed []uint32 // real sequence numbers
	for i, msg := range v.fs.msgs {
		if uids != nil && !uids.Contains(msg.uid) {
			continue
		}
		if msg.flags.has(imap.FlagDeleted) {
			doomed = append(doomed, uint32(i)+1)
		}
	}
	blobs, err := v.removeLocked(doomed)
	v.fs.mu.Unlock()
	for _, b := range blobs {
		v.m.Blobs.Remove(b)
	}
	return err
}

// removeLocked deletes messages by real sequence number (ascending) and
// queues EXPUNGE updates. fs.mu must be held. Returns blobs to delete.
func (v *View) removeLocked(seqs []uint32) ([]string, error) {
	if len(seqs) == 0 {
		return nil, nil
	}
	ctx := context.Background()
	var blobs []string
	var size int64
	err := v.m.DB.InTx(ctx, func(tx *db.Tx) error {
		for _, s := range seqs {
			msg := v.fs.msgs[s-1]
			if _, err := tx.Exec(ctx, "DELETE FROM messages WHERE id = ?", msg.id); err != nil {
				return err
			}
			size += msg.size
			blobs = append(blobs, msg.blob)
		}
		return v.m.Store.AddUsedBytes(ctx, tx, v.Info.MailboxID, -size)
	})
	if err != nil {
		return nil, err
	}
	// Highest first so remaining sequence numbers stay valid.
	for i := len(seqs) - 1; i >= 0; i-- {
		s := seqs[i]
		v.fs.msgs = append(v.fs.msgs[:s-1], v.fs.msgs[s:]...)
		v.fs.tracker.QueueExpunge(s)
	}
	return blobs, nil
}

// Copy copies messages to dest and returns UIDs for COPYUID.
func (v *View) Copy(ctx context.Context, numSet imap.NumSet, dest *FolderInfo, skipQuota bool) (*imap.CopyData, []imap.UID, error) {
	v.fs.mu.Lock()
	matches := v.matchLocked(numSet)
	v.fs.mu.Unlock()

	data := &imap.CopyData{UIDValidity: dest.UIDValidity}
	var copied []imap.UID
	for _, mt := range matches {
		blob, err := v.m.Blobs.Link(mt.msg.blob)
		if err != nil {
			continue // message vanished meanwhile
		}
		res, err := v.m.AppendBlob(ctx, dest, blob, mt.msg.size, AppendOptions{
			Flags: mt.msg.flags.list(), Date: mt.msg.date, SkipQuota: skipQuota,
		})
		if err != nil {
			v.m.Blobs.Remove(blob)
			return nil, nil, err
		}
		data.UIDValidity = res.UIDValidity
		data.SourceUIDs.AddNum(mt.msg.uid)
		data.DestUIDs.AddNum(res.UID)
		copied = append(copied, mt.msg.uid)
	}
	return data, copied, nil
}

// Move copies messages to dest and removes them here.
func (v *View) Move(ctx context.Context, numSet imap.NumSet, dest *FolderInfo) (*imap.CopyData, error) {
	if v.ReadOnly {
		return nil, &imap.Error{Type: imap.StatusResponseTypeNo, Text: "Mailbox is read-only"}
	}
	data, uids, err := v.Copy(ctx, numSet, dest, true)
	if err != nil {
		return nil, err
	}
	set := map[imap.UID]bool{}
	for _, u := range uids {
		set[u] = true
	}
	v.fs.mu.Lock()
	var doomed []uint32
	for i, msg := range v.fs.msgs {
		if set[msg.uid] {
			doomed = append(doomed, uint32(i)+1)
		}
	}
	blobs, err := v.removeLocked(doomed)
	v.fs.mu.Unlock()
	for _, b := range blobs {
		v.m.Blobs.Remove(b)
	}
	return data, err
}
