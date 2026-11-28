// Package complete renders shell completion scripts for the two binaries.
//
// A script is built from the command tree a binary documents and from nothing else: the command and
// subcommand names, plus the handful of flags every command shares. Flags the commands own are declared
// inside their own flag sets, so a list of them here would be a second copy that drifts; completing them
// waits for the flag registry docs/IMPLEMENTATION_PLAN.md §5.2.5 describes.
package complete

import (
	"fmt"
	"slices"
	"strings"
)

// Tree is the command tree the way the CLI documents it: one command per line, its subcommands after a
// colon. A command with subcommands of its own writes its whole path before the colon (`uv check: now`).
// Blank lines and lines starting with # are skipped.
type Tree string

// Script is one binary's completion: what the shell completes, the tree behind it, and the flags every
// command takes.
type Script struct {
	// Bin is the command name, e.g. "termit-uv".
	Bin string
	// Tree is the command tree.
	Tree Tree
	// Flags is what each command path takes, as shell words: `{"uv show": "--json --token-file"}`. A path
	// that is absent offers no flags beyond --help, which every command that parses flags accepts.
	//
	// It is kept by hand because the flags are declared inside each command's own flag set. Both binaries
	// hold it to their declarations with a test that reads the source, so a name that drifts out is a
	// failing test rather than a suggestion the binary rejects.
	Flags map[string]string
}

// node is one completion state: the words that select it, and what may follow them.
type node struct {
	path  string
	words []string
}

// Commands is the top level of the tree, in the order it is written.
func (t Tree) Commands() []string {
	var out []string
	seen := map[string]bool{}
	for _, line := range t.lines() {
		name := strings.Fields(strings.SplitN(line, ":", 2)[0])[0]
		if !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	return out
}

// nodes returns the tree as the shell reads it: the top level first, then every path that has
// subcommands of its own.
func (t Tree) nodes() []node {
	out := []node{{path: "", words: t.Commands()}}
	for _, line := range t.lines() {
		path, subs, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		out = append(out, node{path: strings.Join(strings.Fields(path), " "), words: strings.Fields(subs)})
	}
	return out
}

// lines is the tree with blank and comment lines dropped.
func (t Tree) lines() []string {
	var out []string
	for _, line := range strings.Split(string(t), "\n") {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
			out = append(out, line)
		}
	}
	return out
}

// ident is the shell function name a binary's script uses: `termit-uv` becomes `termit_uv`.
func (s Script) ident() string {
	return strings.NewReplacer("-", "_", ".", "_").Replace(s.Bin)
}

// words is the function both shells call to ask what may follow a path. It is plain POSIX shell: one
// case statement, so the two scripts cannot disagree about the tree.
func (s Script) words() string {
	var b strings.Builder
	fmt.Fprintf(&b, "_%s_words() {\n    case \"$1\" in\n", s.ident())
	for _, n := range s.Tree.nodes() {
		fmt.Fprintf(&b, "    \"%s\") echo \"%s\" ;;\n", n.path, strings.Join(n.words, " "))
	}
	b.WriteString("    esac\n}\n")
	return b.String()
}

// flags is the function both shells call to ask what flags a path takes. Sorted by path so the script
// is byte-identical between two runs.
func (s Script) flags() string {
	var b strings.Builder
	fmt.Fprintf(&b, "_%s_flags() {\n    case \"$1\" in\n", s.ident())
	paths := make([]string, 0, len(s.Flags))
	for path := range s.Flags {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	for _, path := range paths {
		fmt.Fprintf(&b, "    \"%s\") echo \"%s\" ;;\n", path, s.Flags[path])
	}
	b.WriteString("    esac\n}\n")
	return b.String()
}

// Bash renders the bash script. It is meant to be sourced from a shell start-up file, or dropped in
// bash-completion's directory as the binary's name.
func (s Script) Bash() string {
	id := s.ident()
	var b strings.Builder
	fmt.Fprintf(&b, "# bash completion for %s; `%s completion bash` writes it, and sourcing it is all it needs.\n",
		s.Bin, s.Bin)
	b.WriteString(s.words())
	b.WriteString(s.flags())
	fmt.Fprintf(&b, `
_%[1]s() {
    local cur prev path word i
    cur=${COMP_WORDS[COMP_CWORD]}
    prev=
    if ((COMP_CWORD > 0)); then prev=${COMP_WORDS[COMP_CWORD-1]}; fi
    case $prev in
        --config|-config|--token-file|-token-file) COMPREPLY=($(compgen -f -- "$cur")); return ;;
    esac
    # A word joins the path only when the path so far expects it, so a flag's value is never mistaken
    # for a subcommand: 'upgrade --to v0.8.0 <TAB>' still completes upgrade's words.
    path=
    for ((i = 1; i < COMP_CWORD; i++)); do
        word=${COMP_WORDS[i]}
        case $word in -*) continue ;; esac
        case " $(_%[1]s_words "$path") " in
            *" $word "*) path=${path:+$path }$word ;;
        esac
    done
    COMPREPLY=($(compgen -W "$(_%[1]s_words "$path") $(_%[1]s_flags "$path") --help" -- "$cur"))
}

complete -F _%[1]s %[2]s
`, id, s.Bin)
	return b.String()
}

// Zsh renders the zsh script. It works both ways zsh accepts a completion: autoloaded from a directory
// on $fpath as `_<binary>`, or sourced from a start-up file.
func (s Script) Zsh() string {
	id := s.ident()
	var b strings.Builder
	fmt.Fprintf(&b, "#compdef %s\n# `%s completion zsh` writes it: put it on $fpath as _%s, or source it.\n",
		s.Bin, s.Bin, s.Bin)
	b.WriteString(s.words())
	b.WriteString(s.flags())
	fmt.Fprintf(&b, `
_%[3]s() {
    local path word i
    case ${words[CURRENT-1]} in
        --config|-config|--token-file|-token-file) _files; return ;;
    esac
    # A word joins the path only when the path so far expects it, so a flag's value is never mistaken
    # for a subcommand.
    path=
    for (( i = 2; i < CURRENT; i++ )); do
        word=${words[i]}
        [[ $word == -* ]] && continue
        if [[ " $(_%[1]s_words "$path") " == *" $word "* ]]; then
            path=${path:+$path }$word
        fi
    done
    local w f
    w=$(_%[1]s_words "$path")
    f=$(_%[1]s_flags "$path")
    local -a cands
    cands=( ${=w} ${=f} --help )
    compadd -- "${cands[@]}"
}

if [ "${funcstack[1]}" = "_%[3]s" ]; then
    _%[3]s "$@"
elif (( $+functions[compdef] )); then
    compdef _%[3]s %[3]s
fi
`, id, s.Bin, s.Bin)
	return b.String()
}
