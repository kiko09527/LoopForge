package runtime

import (
	"agentflow/internal/gitwork"
	"fmt"
	"path/filepath"
	"strconv"
)

// Scope hooks to Git commands in the managed sandbox. No changes to the
// developer's global Git configuration or to files tracked by the project.
func gitPolicyConfig(workspace, guestPath, ticket string) (string, error) {
	dir, err := EnsureControlDirectory(workspace, "runtime", "commit-hooks")
	if err != nil {
		return "", err
	}
	for name, script := range map[string]string{"prepare-commit-msg": prepareSubject, "commit-msg": checkSubject, "pre-push": checkPush, "reference-transaction": protectMasterRef} {
		if err := writeManagedFile(workspace, filepath.Join(dir, name), []byte(script), 0700); err != nil {
			return "", err
		}
	}
	return fmt.Sprintf("[core]\n\thooksPath = %s\n[loopforge]\n\tticket = %s\n", strconv.Quote(guestPath), gitwork.Ticket(ticket)), nil
}

// Allow initial local materialization by git clone, but never advance,
// rename or delete an existing master ref.
const protectMasterRef = `#!/bin/sh
set -eu
[ "$1" = prepared ] || exit 0
while read -r old new ref; do
  case "$ref" in
    refs/heads/master)
      if [ "$old" = "$new" ] && [ -n "$(printf %s "$new" | tr -d 0)" ]; then continue; fi
      case "$old" in
        *[!0]*) ;;
        *) if ! git rev-parse --verify -q HEAD >/dev/null &&
              ! git show-ref --verify --quiet refs/heads/master &&
              [ "$(git rev-parse --verify -q refs/remotes/origin/master || true)" = "$new" ]; then
             continue
           fi;;
      esac
      echo "master 为只读分支，禁止创建、修改或删除" >&2
      exit 1;;
  esac
done
`

const prepareSubject = `#!/bin/sh
set -eu
if [ "$(git symbolic-ref -q HEAD || true)" = refs/heads/master ]; then
  echo "master 为只读分支，请先创建开发分支" >&2
  exit 1
fi
export LC_ALL=C
ticket() {
  printf '%s\n' "$1" | awk 'match(toupper($0), /(^|[^A-Z0-9])KHJZ-[0-9][0-9][0-9][0-9][0-9][0-9]([^0-9]|$)/) {
    id=substr(toupper($0),RSTART,RLENGTH);sub(/^[^K]/,"",id);print substr(id,1,11);exit
  }'
}
first=$(sed -n '1p' "$1")
summary=$(printf '%s\n' "$first" | sed -E 's/^[[:space:]]*//;s/^[Kk][Hh][Jj][Zz]-[0-9]+[[:space:]:-]*//;s/^：//;s/^[[:space:]]*//')
case "$summary" in ""|"#"*) exit 0;; esac
id=$(ticket "$(git config --system --get loopforge.ticket || true)")
if [ -z "$id" ]; then id=$(ticket "$(git symbolic-ref -q --short HEAD || true)"); fi
if [ -z "$id" ]; then id=$(ticket "$first"); fi
if [ -z "$id" ]; then
  number=$(od -An -N4 -tu4 /dev/urandom | tr -d ' ')
  test -n "$number"
  id="KHJZ-$((100000 + number % 900000))"
fi
tmp=$(mktemp "$1.lf-XXXXXX")
trap 'rm -f "$tmp"' EXIT
printf '%s:%s\n' "$id" "$summary" > "$tmp"
sed '1d' "$1" >> "$tmp"
mv "$tmp" "$1"
`

const checkSubject = `#!/bin/sh
set -eu
sed -n '1p' "$1" | LC_ALL=C grep -Eq '^KHJZ-[0-9]{6}:[^[:space:]:]' || {
  echo '提交标题必须为 KHJZ-六位数字:简要信息' >&2
  exit 1
}
`

const checkPush = `#!/bin/sh
set -eu
while read -r localref localsha remoteref remotesha; do
  if [ "$remoteref" = refs/heads/master ]; then
    echo "平台禁止创建、修改或删除远端 master" >&2
    exit 1
  fi
  case "$localsha" in *[!0]*) ;; *) continue;; esac
  case "$remoteref" in refs/heads/*) ;; *) continue;; esac
  set -- "$localsha"
  if git cat-file -e "$remotesha^{commit}" 2>/dev/null; then set -- "$@" "^$remotesha"; fi
  subjects=$(git log --no-show-signature --format='%H %s' "$@" --not --remotes --)
  if [ -n "$subjects" ]; then
    printf '%s\n' "$subjects" | LC_ALL=C awk '!/^[0-9a-f]+ KHJZ-[0-9][0-9][0-9][0-9][0-9][0-9]:[^[:space:]:]/ {print "提交 " $1 " 必须使用 KHJZ-六位数字:简要信息" > "/dev/stderr";exit 1}'
  fi
done
`
