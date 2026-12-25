package gitwork

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"strings"
)

var ticketPattern = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(KHJZ-[0-9]{6})(?:[^0-9]|$)`)
var ticketPrefix = regexp.MustCompile(`(?i)^KHJZ-[0-9]+[[:space:]:：-]*`)
var validSubject = regexp.MustCompile(`^KHJZ-[0-9]{6}:[^[:space:]：:]`)
var ErrCommitSubject = errors.New("提交标题必须为 KHJZ-六位数字:简要信息")

type ticketKey struct{}

func WithTicket(ctx context.Context, title string) context.Context {
	return context.WithValue(ctx, ticketKey{}, Ticket(title))
}
func ContextTicket(ctx context.Context) string {
	title, _ := ctx.Value(ticketKey{}).(string)
	return title
}
func commitSubject(ctx context.Context, branch, message string) (string, error) {
	return CommitMessage(ContextTicket(ctx), branch, message)
}

func Ticket(text string) string {
	if m := ticketPattern.FindStringSubmatch(text); m != nil {
		return strings.ToUpper(m[1])
	}
	return ""
}

// CommitMessage normalizes the subject only. A requirement takes precedence
// over a branch and an explicitly supplied prefix. Never rewrite old commits.
func CommitMessage(title, branch, message string) (string, error) {
	first, body, hasBody := strings.Cut(strings.TrimSpace(message), "\n")
	key := Ticket(title)
	if key == "" {
		key = Ticket(branch)
	}
	if key == "" {
		key = Ticket(first)
	}
	if key == "" {
		number, err := rand.Int(rand.Reader, big.NewInt(900000))
		if err != nil {
			return "", err
		}
		key = fmt.Sprintf("KHJZ-%06d", 100000+number.Int64())
	}
	summary := strings.TrimSpace(ticketPrefix.ReplaceAllString(strings.TrimSpace(first), ""))
	if summary == "" || strings.HasPrefix(summary, ":") || strings.HasPrefix(summary, "：") {
		return "", ErrCommitSubject
	}
	out := key + ":" + summary
	if hasBody {
		out += "\n" + body
	}
	return out, nil
}

// Push checks every outgoing commit, even when an agent already created it.
// Remote tracking refs exclude previously published history.
func Push(ctx context.Context, dir string, args ...string) (string, error) {
	if err := checkPush(args); err != nil {
		return "", err
	}
	ref, _, _ := strings.Cut(args[len(args)-1], ":")
	if ref == "" || strings.HasPrefix(ref, "-") {
		return "", ErrCommitSubject
	}
	log, err := C(ctx, dir, "log", "--no-show-signature", "--format=%H %s", ref, "--not", "--remotes=origin", "--")
	if err != nil {
		return "", fmt.Errorf("无法校验待推送提交: %w", err)
	}
	for _, line := range strings.Split(log, "\n") {
		if line == "" {
			continue
		}
		id, subject, _ := strings.Cut(line, " ")
		if !validSubject.MatchString(subject) {
			return "", fmt.Errorf("%w，请修正提交 %.12s 后重试", ErrCommitSubject, id)
		}
	}
	return C(ctx, dir, append([]string{"push"}, args...)...)
}
