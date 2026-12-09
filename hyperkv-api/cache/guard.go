package cache

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
)

const ContextualQuerySep = " -> "

// NormalizeQuestion 规范化问题文本（去首尾空白、ASCII 转小写、去末尾中英文标点），提升精确与语义缓存命中率
func NormalizeQuestion(question string) string {
	norm := strings.ToLower(strings.TrimSpace(question))
	norm = strings.TrimRight(norm, "？?。!！，, ")
	return strings.TrimSpace(norm)
}

// BuildKey 将规范化后的问题构造为精确问答缓存 Key
func BuildKey(question string) string {
	norm := NormalizeQuestion(question)
	if len(norm) <= 512 {
		return "qa:" + norm
	}
	sum := sha256.Sum256([]byte(norm))
	return "qa:sha256:" + hex.EncodeToString(sum[:])
}

func IsContextualCacheQuery(query string) bool {
	return strings.Contains(query, ContextualQuerySep)
}

func splitContextualCacheQuery(query string) (topic, followUp string, ok bool) {
	idx := strings.LastIndex(query, ContextualQuerySep)
	if idx < 0 {
		return "", query, false
	}
	return strings.TrimSpace(query[:idx]), strings.TrimSpace(query[idx+len(ContextualQuerySep):]), true
}

type langPattern struct {
	tag string
	re  *regexp.Regexp
}

var langPatterns = []langPattern{
	{tag: "cpp", re: regexp.MustCompile(`(?i)(c\+\+|(^|[^a-z])cpp([^a-z]|$))`)},
	{tag: "csharp", re: regexp.MustCompile(`(?i)(c#|csharp)`)},
	{tag: "c", re: regexp.MustCompile(`(?i)(c语言|(^|[^a-z+#])c([^a-z+#]|$))`)},
	{tag: "python", re: regexp.MustCompile(`(?i)(python|(^|[^a-z])py([^a-z]|$))`)},
	{tag: "javascript", re: regexp.MustCompile(`(?i)(javascript|(^|[^a-z])js([^a-z]|$))`)},
	{tag: "typescript", re: regexp.MustCompile(`(?i)(typescript|(^|[^a-z])ts([^a-z]|$))`)},
	{tag: "java", re: regexp.MustCompile(`(?i)(^|[^a-z])java([^a-z]|$)`)},
	{tag: "go", re: regexp.MustCompile(`(?i)(golang|go语言|(^|[^a-z])go([^a-z]|$))`)},
	{tag: "rust", re: regexp.MustCompile(`(?i)(^|[^a-z])rust([^a-z]|$)`)},
	{tag: "php", re: regexp.MustCompile(`(?i)(^|[^a-z])php([^a-z]|$)`)},
	{tag: "ruby", re: regexp.MustCompile(`(?i)(^|[^a-z])ruby([^a-z]|$)`)},
	{tag: "swift", re: regexp.MustCompile(`(?i)(^|[^a-z])swift([^a-z]|$)`)},
	{tag: "kotlin", re: regexp.MustCompile(`(?i)(^|[^a-z])kotlin([^a-z]|$)`)},
	{tag: "sql", re: regexp.MustCompile(`(?i)(^|[^a-z])sql([^a-z]|$)`)},
	{tag: "shell", re: regexp.MustCompile(`(?i)(^|[^a-z])(bash|shell)([^a-z]|$)`)},
}

func extractLangTags(text string) map[string]struct{} {
	tags := make(map[string]struct{})
	cleaned := strings.ToLower(text)
	if langPatterns[0].re.MatchString(cleaned) {
		tags["cpp"] = struct{}{}
		cleaned = strings.ReplaceAll(cleaned, "c++", " ")
		cleaned = strings.ReplaceAll(cleaned, "cpp", " ")
	}
	if langPatterns[1].re.MatchString(cleaned) {
		tags["csharp"] = struct{}{}
		cleaned = strings.ReplaceAll(cleaned, "c#", " ")
		cleaned = strings.ReplaceAll(cleaned, "csharp", " ")
	}
	for _, lp := range langPatterns[2:] {
		if lp.re.MatchString(cleaned) {
			tags[lp.tag] = struct{}{}
		}
	}
	return tags
}

func langTagsConflict(a, b string) bool {
	l1 := extractLangTags(a)
	l2 := extractLangTags(b)
	if len(l1) == 0 || len(l2) == 0 {
		return false
	}
	for tag := range l1 {
		if _, ok := l2[tag]; ok {
			return false
		}
	}
	return true
}

// IsSemanticCandidateCompatible 校验语义候选是否与当前查询兼容：
// 1. 独立问题只匹配独立问题，语境化追问只匹配语境化追问，防止串台；
// 2. 防止编程语言冲突（如“用python写红黑树”误命中“用c语言写红黑树”）。
func IsSemanticCandidateCompatible(query, candidateQuestion string) bool {
	t1, f1, ctx1 := splitContextualCacheQuery(query)
	t2, f2, ctx2 := splitContextualCacheQuery(candidateQuestion)
	if ctx1 != ctx2 {
		return false
	}
	if ctx1 {
		if langTagsConflict(t1, t2) || langTagsConflict(f1, f2) {
			return false
		}
		return true
	}
	return !langTagsConflict(query, candidateQuestion)
}
