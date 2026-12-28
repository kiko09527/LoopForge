package runtime

import (
	"agentflow/internal/domain"
	"agentflow/internal/gitwork"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Scope hooks to Git commands in the managed sandbox. No changes to the
// developer's global Git configuration or to files tracked by the project.
func gitPolicyConfig(workspace, guestPath string, credentials RunCredentials) (string, error) {
	dir, err := EnsureControlDirectory(workspace, "runtime", "commit-hooks")
	if err != nil {
		return "", err
	}
	for name, script := range map[string]string{"lf-branch": branchCommand, "prepare-commit-msg": prepareSubject, "commit-msg": checkSubject, "pre-push": checkPush, "reference-transaction": protectMasterRef} {
		if err := writeManagedFile(workspace, filepath.Join(dir, name), []byte(script), 0700); err != nil {
			return "", err
		}
	}
	config := fmt.Sprintf("[core]\n\thooksPath = %s\n[loopforge]\n\tticket = %s\n", strconv.Quote(guestPath), gitwork.Ticket(credentials.GitTicket))
	if project := credentials.GitBranchProject; project != "" {
		owner := credentials.GitBranchOwner
		scope := "-" + owner + "-" + project
		if owner == "" || strings.Contains(scope, "/") || !domain.ValidNewWorkBranchName("Feature-x"+scope+"1000") {
			return "", fmt.Errorf("缺少合法的项目 ID 或用户登录名")
		}
		config += fmt.Sprintf("\tscope = %s\n[alias]\n\tlf-branch = %s\n", strconv.Quote(scope), strconv.Quote("!sh \"$(git config --system core.hooksPath)/lf-branch\""))
	}
	if os.Getenv("LOOPFORGE_IPAAS_LINKS") == "1" {
		data, err := os.ReadFile(os.Getenv("LOOPFORGE_REPOSITORY_CATALOG_FILE"))
		var rows []struct{ Name string }
		if err != nil || json.Unmarshal(data, &rows) != nil {
			return "", fmt.Errorf("无法读取 iPaaS 清单")
		}
		config += "[loopforge]\n"
		for _, row := range rows {
			if row.Name != "member-python" {
				config += "\tmanaged = " + strconv.Quote(row.Name) + "\n"
			}
		}
	}
	return config, nil
}

const branchPolicy = `
scope=$(git config --system --get loopforge.scope || true)
prefix() {
  url=$1
  url=${url%/}
  repo=${url##*/}
  repo=${repo##*:}
  repo=${repo%.git}
  [ -n "$repo" ] && [ -n "$scope" ] || { echo "需要工程远端地址和项目用户身份" >&2; exit 1; }
  if git config --system --get-all loopforge.managed | grep -Fxq -- "$repo"; then
    echo "该工程必须通过 iPaaS 创建任务和分支，请获取已创建的远端分支" >&2
    exit 1
  fi
  stem="Feature-$repo$scope"
  git check-ref-format --branch "${stem}1000" >/dev/null
}
check_name() {
  case "$1" in
    "refs/heads/$stem"[1-9][0-9][0-9][0-9]) return;;
  esac
  echo "新分支必须为 $stem 加四位数字，请使用 git lf-branch" >&2
  exit 1
}
`

const branchCommand = `#!/bin/sh
set -eu
` + branchPolicy + `
prefix "$(git remote get-url origin)"
[ "$#" -le 1 ] || exit 1
base=$(git rev-parse --verify --end-of-options "${1:-HEAD}^{commit}")
attempt=0
while [ "$attempt" -lt 10 ]; do
  attempt=$((attempt+1))
  num=$(od -An -N2 -tu2 /dev/urandom | tr -d ' ')
  [ "$num" -lt 63000 ] || continue
  branch="$stem$((1000+num%9000))"
  git show-ref --verify --quiet "refs/heads/$branch" && continue
  git show-ref --verify --quiet "refs/remotes/origin/$branch" && continue
  git checkout -b "$branch" "$base"
  echo "$branch"
  exit 0
done
echo "未能分配新分支，请稍后重试" >&2
exit 1
`

// Allow initial local materialization by git clone, but never advance,
// rename or delete an existing master ref.
const protectMasterRef = `#!/bin/sh
set -eu
[ "$1" = prepared ] || exit 0
` + branchPolicy + `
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
    refs/heads/*)
      [ -n "$scope" ] || continue
      case "$new" in *[!0]*) ;; *) continue;; esac
      git show-ref --verify --quiet "$ref" && continue
      tracking="refs/remotes/origin/${ref#refs/heads/}"
      if [ "$(git rev-parse --verify -q "$tracking" || true)" = "$new" ]; then continue; fi
      prefix "$(git remote get-url origin)"
      check_name "$ref";;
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
` + branchPolicy + `
target=$2
while read -r localref localsha remoteref remotesha; do
  if [ "$remoteref" = refs/heads/master ]; then
    echo "平台禁止创建、修改或删除远端 master" >&2
    exit 1
  fi
  case "$localsha" in *[!0]*) ;; *) continue;; esac
  case "$remoteref" in refs/heads/*) ;; *) continue;; esac
  case "$remotesha" in
    *[!0]*) ;;
    *) if [ -n "$scope" ]; then prefix "$target"; check_name "$remoteref"; fi;;
  esac
  set -- "$localsha"
  if git cat-file -e "$remotesha^{commit}" 2>/dev/null; then set -- "$@" "^$remotesha"; fi
  subjects=$(git log --no-show-signature --format='%H %s' "$@" --not --remotes --)
  if [ -n "$subjects" ]; then
    printf '%s\n' "$subjects" | LC_ALL=C awk '!/^[0-9a-f]+ KHJZ-[0-9][0-9][0-9][0-9][0-9][0-9]:[^[:space:]:]/ {print "提交 " $1 " 必须使用 KHJZ-六位数字:简要信息" > "/dev/stderr";exit 1}'
  fi
done
`
