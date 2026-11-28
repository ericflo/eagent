package main

import (
	"flag"
	"io"
	"slices"
	"testing"
)

// The eighteenth review, finding 14. A flag's value may be "--": it is the
// flag's value, as on main, and the flags after it are still read. (The
// "--" that ends the flags was told from the last argument the flag
// package took, which a value "--" is too: `eagent --answer -- resume s1
// --verbose` then started a new session whose prompt was "resume s1
// --verbose".) A "--" where a flag could stand still ends the flags, also
// right after a flag that takes "--" for its value.
func TestAFlagsValueOfTwoDashesDoesNotEndTheFlags(t *testing.T) {
	for _, c := range []struct {
		name     string
		args     []string
		answer   string
		verbose  bool
		rest     []string
		commands int
	}{
		{name: "the value of a flag", args: []string{"--answer", "--", "resume", "s1", "--verbose"}, answer: "--", verbose: true, rest: []string{"resume", "s1"}, commands: 2},
		{name: "the value of a flag, written with =", args: []string{"--answer=--", "resume", "s1", "--verbose"}, answer: "--", verbose: true, rest: []string{"resume", "s1"}, commands: 2},
		{name: "the end of the flags after a flag that takes none", args: []string{"--verbose", "--", "resume", "--answer", "x"}, verbose: true, rest: []string{"resume", "--answer", "x"}, commands: 0},
		{name: "the end of the flags after a flag and its value", args: []string{"--answer", "yes", "--", "help", "--verbose"}, answer: "yes", rest: []string{"help", "--verbose"}, commands: 0},
		{name: "a value, and then the end of the flags", args: []string{"--answer", "--", "--", "--verbose"}, answer: "--", rest: []string{"--verbose"}, commands: 0},
		{name: "a value that names a flag, and then the end of the flags", args: []string{"--answer", "--answer", "--", "help"}, answer: "--answer", rest: []string{"help"}, commands: 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			fs := flag.NewFlagSet("eagent", flag.ContinueOnError)
			fs.SetOutput(io.Discard)
			answer := fs.String("answer", "", "")
			verbose := fs.Bool("verbose", false, "")
			rest, commands, err := parseArgs(fs, c.args)
			if err != nil || *answer != c.answer || *verbose != c.verbose || !slices.Equal(rest, c.rest) || commands != c.commands {
				t.Fatalf("parseArgs(%q): answer %q, verbose %v, the rest %q of which %d before a \"--\", error %v; want answer %q, verbose %v, the rest %q of which %d",
					c.args, *answer, *verbose, rest, commands, err, c.answer, c.verbose, c.rest, c.commands)
			}
		})
	}
}
