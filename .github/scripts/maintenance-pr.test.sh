#!/usr/bin/env bash
# Local tests for maintenance-pr.sh. Every scenario runs against a throwaway
# bare remote and a fake `gh` on PATH; nothing touches the real remote.
set -uo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
SCRIPT="$SCRIPT_DIR/maintenance-pr.sh"
BOT_EMAIL="41898282+github-actions[bot]@users.noreply.github.com"
PASS=0
FAIL=0

ok() {
	PASS=$((PASS + 1))
	echo "ok - $1"
}

not_ok() {
	FAIL=$((FAIL + 1))
	echo "FAIL - $1" >&2
}

assert_eq() { # name expected actual
	if [ "$2" = "$3" ]; then ok "$1"; else
		not_ok "$1 (expected '$2', got '$3')"
	fi
}

# --- decide() matrix -------------------------------------------------------

decide_case() { # name expected has_changes branch_exists open_pr contained human
	local name="$1" expected="$2"
	local actual
	actual="$(HAS_CHANGES="$3" BRANCH_EXISTS="$4" OPEN_PR="$5" \
		CONTAINED="$6" HUMAN_COMMITS="$7" bash "$SCRIPT" decide)"
	assert_eq "decide: $name" "$expected" "$actual"
}

decide_case "no changes, no branch" noop false false "" false 0
decide_case "no changes, human branch untouched" noop false true "" false 3
decide_case "changes, no branch" create true false "" false 0
decide_case "changes, contained branch" reuse-contained true true "" true 0
decide_case "changes, maintenance residue" reset-residue true true "" false 0
decide_case "changes, open PR" update-pr true true 7 false 0
decide_case "changes, human commits, no PR" fail-human-commits true true "" false 1
decide_case "changes, human commits, open PR" fail-human-commits true true 7 false 2

# --- publish() integration against a local bare remote ---------------------

# Builds: $WORK/remote.git (bare, main seeded), $WORK/work (clone on main),
# $WORK/bin/gh (fake recording calls to $GH_LOG, printing $FAKE_OPEN_PR).
setup_scenario() {
	WORK="$(mktemp -d)"
	export GH_LOG="$WORK/gh.log"
	: >"$GH_LOG"
	unset FAKE_OPEN_PR
	mkdir -p "$WORK/bin"
	cat >"$WORK/bin/gh" <<'EOF'
#!/usr/bin/env bash
echo "gh $*" >>"$GH_LOG"
if [ "$1 $2" = "pr list" ]; then
	[ -n "${FAKE_OPEN_PR:-}" ] && echo "$FAKE_OPEN_PR"
fi
exit 0
EOF
	chmod +x "$WORK/bin/gh"

	git init --quiet --bare -b main "$WORK/remote.git"
	git clone --quiet "$WORK/remote.git" "$WORK/work" 2>/dev/null
	(
		cd "$WORK/work"
		git config user.name "Human Dev"
		git config user.email "human@example.com"
		printf 'module example.com/x\n\ngo 1.26\n' >go.mod
		: >go.sum
		git add go.mod go.sum
		git commit --quiet -m "feat: seed"
		git push --quiet origin main
	)
}

teardown_scenario() {
	rm -rf "$WORK"
}

remote_sha() { # branch
	git --git-dir="$WORK/remote.git" rev-parse "refs/heads/$1" 2>/dev/null
}

remote_parent() { # branch
	git --git-dir="$WORK/remote.git" rev-parse "refs/heads/$1^" 2>/dev/null
}

# Push a chore branch on top of main with the given identity and subject.
push_chore() { # name email subject
	(
		cd "$WORK/work"
		git checkout --quiet -b chore origin/main
		echo "// $3" >>go.mod
		git add go.mod
		git -c user.name="$1" -c user.email="$2" commit --quiet -m "$3"
		git push --quiet origin chore
		git checkout --quiet main
		git branch --quiet -D chore
	)
}

# Simulate the dependency update in the working tree (HEAD stays on main).
make_update() {
	echo "// updated dependency" >>"$WORK/work/go.mod"
}

run_publish() {
	(
		cd "$WORK/work"
		PATH="$WORK/bin:$PATH" bash "$SCRIPT" publish
	)
}

# 1. No chore branch: create it and open a PR.
setup_scenario
main_sha="$(remote_sha main)"
make_update
if run_publish >"$WORK/out" 2>&1; then ok "create: publish succeeds"; else not_ok "create: publish succeeds"; cat "$WORK/out" >&2; fi
assert_eq "create: chore parent is main" "$main_sha" "$(remote_parent chore)"
assert_eq "create: PR created" "1" "$(grep -c 'gh pr create' "$GH_LOG")"
teardown_scenario

# 2. chore contained in main: reuse it, open a PR.
setup_scenario
main_sha="$(remote_sha main)"
git --git-dir="$WORK/remote.git" update-ref refs/heads/chore "$main_sha"
make_update
if run_publish >"$WORK/out" 2>&1; then ok "reuse-contained: publish succeeds"; else not_ok "reuse-contained: publish succeeds"; cat "$WORK/out" >&2; fi
assert_eq "reuse-contained: chore parent is main" "$main_sha" "$(remote_parent chore)"
assert_eq "reuse-contained: PR created" "1" "$(grep -c 'gh pr create' "$GH_LOG")"
teardown_scenario

# 3. chore is residue of a previous maintenance run, no open PR: reset it.
setup_scenario
main_sha="$(remote_sha main)"
push_chore "github-actions[bot]" "$BOT_EMAIL" "chore: update Go dependencies"
residue_sha="$(remote_sha chore)"
make_update
if run_publish >"$WORK/out" 2>&1; then ok "reset-residue: publish succeeds"; else not_ok "reset-residue: publish succeeds"; cat "$WORK/out" >&2; fi
assert_eq "reset-residue: chore rebuilt on main" "$main_sha" "$(remote_parent chore)"
if [ "$(remote_sha chore)" != "$residue_sha" ]; then ok "reset-residue: residue commit replaced"; else not_ok "reset-residue: residue commit replaced"; fi
assert_eq "reset-residue: PR created" "1" "$(grep -c 'gh pr create' "$GH_LOG")"
teardown_scenario

# 4. Open PR from chore: update the same branch and PR, never create another.
setup_scenario
main_sha="$(remote_sha main)"
push_chore "github-actions[bot]" "$BOT_EMAIL" "chore: update Go dependencies"
export FAKE_OPEN_PR=7
make_update
if run_publish >"$WORK/out" 2>&1; then ok "update-pr: publish succeeds"; else not_ok "update-pr: publish succeeds"; cat "$WORK/out" >&2; fi
assert_eq "update-pr: chore rebuilt on main" "$main_sha" "$(remote_parent chore)"
assert_eq "update-pr: existing PR edited" "1" "$(grep -c 'gh pr edit 7' "$GH_LOG")"
assert_eq "update-pr: no new PR" "0" "$(grep -c 'gh pr create' "$GH_LOG" || true)"
teardown_scenario

# 5. Human commits on chore, no PR: fail clearly and overwrite nothing.
setup_scenario
push_chore "Human Dev" "human@example.com" "feat: work in progress"
human_sha="$(remote_sha chore)"
make_update
if run_publish >"$WORK/out" 2>&1; then not_ok "fail-human: publish must fail"; else ok "fail-human: publish fails"; fi
assert_eq "fail-human: chore untouched" "$human_sha" "$(remote_sha chore)"
assert_eq "fail-human: no PR calls" "0" "$(grep -cE 'gh pr (create|edit)' "$GH_LOG" || true)"
if grep -q "human commit" "$WORK/out"; then ok "fail-human: clear message"; else not_ok "fail-human: clear message"; fi
teardown_scenario

# 6. Human commits on chore with an open PR: still refuse to overwrite.
setup_scenario
push_chore "Human Dev" "human@example.com" "feat: work in progress"
human_sha="$(remote_sha chore)"
export FAKE_OPEN_PR=7
make_update
if run_publish >"$WORK/out" 2>&1; then not_ok "fail-human-pr: publish must fail"; else ok "fail-human-pr: publish fails"; fi
assert_eq "fail-human-pr: chore untouched" "$human_sha" "$(remote_sha chore)"
teardown_scenario

# 7. No dependency changes: succeed without touching a human chore branch.
setup_scenario
push_chore "Human Dev" "human@example.com" "feat: work in progress"
human_sha="$(remote_sha chore)"
if run_publish >"$WORK/out" 2>&1; then ok "noop: publish succeeds"; else not_ok "noop: publish succeeds"; cat "$WORK/out" >&2; fi
assert_eq "noop: chore untouched" "$human_sha" "$(remote_sha chore)"
assert_eq "noop: no PR calls" "0" "$(grep -cE 'gh pr (create|edit)' "$GH_LOG" || true)"
teardown_scenario

echo
echo "maintenance-pr tests: $PASS passed, $FAIL failed"
[ "$FAIL" -eq 0 ]
