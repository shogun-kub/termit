package complete

import (
	"os/exec"
	"strings"
	"testing"
)

// testTree exercises the three shapes a line can have: a bare command, one with subcommands, and a
// command whose subcommands have subcommands of their own.
const testTree = Tree(`# a comment
init
doctor
device: list add remove
uv: show list
uv check: now
`)

func TestCommandsIsTheTopLevelWithoutRepeats(t *testing.T) {
	t.Parallel()
	got := testTree.Commands()
	want := []string{"init", "doctor", "device", "uv"}
	if len(got) != len(want) {
		t.Fatalf("Commands() = %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("Commands()[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestTheScriptCarriesEveryPath(t *testing.T) {
	t.Parallel()
	script := Script{
		Bin:   "termit-test",
		Tree:  testTree,
		Flags: map[string]string{"uv show": "--json --token-file"},
	}.Bash()
	for _, want := range []string{
		`"") echo "init doctor device uv" ;;`,
		`"device") echo "list add remove" ;;`,
		`"uv check") echo "now" ;;`,
		`"uv show") echo "--json --token-file" ;;`,
		`complete -F _termit_test termit-test`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("the bash script is missing %q:\n%s", want, script)
		}
	}
}

// The scripts are shell text nobody compiles: without this, a quoting mistake ships and the only symptom
// is a completion that silently does nothing. Skipped where the shell is not installed.
func TestTheScriptsAreValidShell(t *testing.T) {
	t.Parallel()
	script := Script{Bin: "termit-test", Tree: testTree, Flags: map[string]string{"uv show": "--json"}}
	for _, tc := range []struct {
		shell string
		text  string
	}{
		{"bash", script.Bash()},
		{"zsh", script.Zsh()},
	} {
		t.Run(tc.shell, func(t *testing.T) {
			t.Parallel()
			path, err := exec.LookPath(tc.shell)
			if err != nil {
				t.Skipf("%s is not installed", tc.shell)
			}
			// A shell that cannot start is not a script defect: a confined host may have the binary but
			// refuse to run it, and the result then looks like a rejected script with no message.
			if err := exec.Command(path, "-c", "exit 0").Run(); err != nil {
				t.Skipf("%s is installed but cannot run here: %v", tc.shell, err)
			}
			check := exec.Command(path, "-n") // parse only, run nothing
			check.Stdin = strings.NewReader(tc.text)
			if out, err := check.CombinedOutput(); err != nil {
				t.Errorf("%s -n rejected the script: %v\n%s\n%s", tc.shell, err, out, tc.text)
			}
		})
	}
}
