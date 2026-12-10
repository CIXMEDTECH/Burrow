package mailstore

import (
	"sort"
	"strings"

	"github.com/emersion/go-imap/v2"
)

var systemFlags = map[string]imap.Flag{
	`\seen`:     imap.FlagSeen,
	`\answered`: imap.FlagAnswered,
	`\flagged`:  imap.FlagFlagged,
	`\deleted`:  imap.FlagDeleted,
	`\draft`:    imap.FlagDraft,
}

// canonicalFlag returns the standard spelling of system flags and leaves
// keywords as they are.
func canonicalFlag(f imap.Flag) imap.Flag {
	if sf, ok := systemFlags[strings.ToLower(string(f))]; ok {
		return sf
	}
	return f
}

func flagKey(f imap.Flag) string { return strings.ToLower(string(f)) }

// flagSet is a small ordered set of flags.
type flagSet []imap.Flag

func parseFlags(s string) flagSet {
	var fs flagSet
	for _, f := range strings.Fields(s) {
		fs = fs.add(imap.Flag(f))
	}
	return fs
}

func (fs flagSet) String() string {
	parts := make([]string, len(fs))
	for i, f := range fs {
		parts[i] = string(f)
	}
	return strings.Join(parts, " ")
}

func (fs flagSet) has(f imap.Flag) bool {
	k := flagKey(f)
	for _, x := range fs {
		if flagKey(x) == k {
			return true
		}
	}
	return false
}

func (fs flagSet) add(f imap.Flag) flagSet {
	f = canonicalFlag(f)
	if f == "" || flagKey(f) == `\recent` || fs.has(f) {
		return fs
	}
	out := append(append(flagSet{}, fs...), f)
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func (fs flagSet) remove(f imap.Flag) flagSet {
	k := flagKey(f)
	out := flagSet{}
	for _, x := range fs {
		if flagKey(x) != k {
			out = append(out, x)
		}
	}
	return out
}

func (fs flagSet) list() []imap.Flag {
	if fs == nil {
		return []imap.Flag{}
	}
	return append([]imap.Flag{}, fs...)
}

// apply returns the result of a STORE operation.
func (fs flagSet) apply(op imap.StoreFlagsOp, flags []imap.Flag) flagSet {
	switch op {
	case imap.StoreFlagsSet:
		out := flagSet{}
		for _, f := range flags {
			out = out.add(f)
		}
		return out
	case imap.StoreFlagsAdd:
		out := fs
		for _, f := range flags {
			out = out.add(f)
		}
		return out
	case imap.StoreFlagsDel:
		out := fs
		for _, f := range flags {
			out = out.remove(f)
		}
		return out
	}
	return fs
}

func (fs flagSet) equal(o flagSet) bool {
	if len(fs) != len(o) {
		return false
	}
	for i := range fs {
		if fs[i] != o[i] {
			return false
		}
	}
	return true
}
