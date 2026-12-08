package server

import (
	"regexp"
	"strings"
)

const contextualQuerySep = " -> "

// nonCacheableFollowUps 明确要求换答案、续写截断或针对特定报错排错的追问，不走缓存
var nonCacheableFollowUps = map[string]struct{}{
	"继续": {}, "接着说": {}, "继续写": {}, "继续说": {}, "接着写": {},
	"换一个": {}, "再来一个": {}, "重新生成": {}, "重写一个": {}, "换种写法": {},
	"不对": {}, "错了": {}, "不行": {}, "好的": {}, "嗯": {}, "谢谢": {},
}

var nonCacheableCues = []string{
	"换一个", "换种", "重新生成", "再来一个", "报错", "编译不过", "运行报错", "第几行",
}

// shortFollowUps 依赖上一轮主题的简短追问（通过拼装“上一轮主题 -> 当前追问”实现语境化缓存命中）
var shortFollowUps = map[string]struct{}{
	"展开说说": {}, "详细说说": {}, "为什么": {}, "怎么改": {}, "然后呢": {}, "还有吗": {},
	"举个例子": {}, "简化一下": {}, "优化一下": {}, "加注释": {}, "写个测试": {}, "能运行吗": {}, "解释一下": {},
}

// contextAnaphoraCues 指代/修改前文的高置信特征词
var contextAnaphoraCues = []string{
	"上面", "上述", "前面", "刚才", "刚刚", "上一", "这段", "这个代码", "这份代码",
	"该函数", "这个函数", "把它", "将它", "给它", "它的", "改成", "换成", "转为", "转成",
	"翻译成", "优化一下", "重构一下", "修改一下", "改一下", "补充一下", "删掉", "去掉",
	"加上", "基于上", "在此基础上",
}

// isNonCacheableFollowUp 判断是否属于强随机/纠错/续写类追问，这类请求不应命中缓存
func isNonCacheableFollowUp(question string) bool {
	q := strings.ToLower(strings.TrimSpace(question))
	q = strings.TrimRight(q, "？?。!！，, ")
	if q == "" {
		return true
	}
	if _, ok := nonCacheableFollowUps[q]; ok {
		return true
	}
	for _, cue := range nonCacheableCues {
		if strings.Contains(q, cue) {
			return true
		}
	}
	return false
}

// isContextDependentFollowUp 判断当前问题是否依赖上文主题。
// 返回 false 说明当前问题语义自洽，直接按独立问题查/写 HyperKV 缓存；
// 返回 true 说明需要拼装“上一轮主题 -> 当前追问”做语境化精确/语义缓存检索。
func isContextDependentFollowUp(question string) bool {
	if isNonCacheableFollowUp(question) {
		return true
	}
	q := strings.ToLower(strings.TrimSpace(question))
	q = strings.TrimRight(q, "？?。!！，, ")
	if _, ok := shortFollowUps[q]; ok {
		return true
	}
	for _, cue := range contextAnaphoraCues {
		if strings.Contains(q, cue) {
			return true
		}
	}
	return false
}

// buildContextualCacheQuery 构造语境化缓存查询串：“上一轮主题 -> 当前追问”
// 让“把它改成C++版本”与“换成C++实现”在同一主题下命中语义缓存，同时隔离不同主题（如红黑树 vs 快排）。
func buildContextualCacheQuery(topicAnchor, followUp string) string {
	topic := strings.TrimSpace(topicAnchor)
	curr := strings.TrimSpace(followUp)
	if topic == "" {
		return curr
	}
	return topic + contextualQuerySep + curr
}

func isContextualCacheQuery(query string) bool {
	return strings.Contains(query, contextualQuerySep)
}

func splitContextualCacheQuery(query string) (topic, followUp string, ok bool) {
	idx := strings.LastIndex(query, contextualQuerySep)
	if idx < 0 {
		return "", query, false
	}
	return strings.TrimSpace(query[:idx]), strings.TrimSpace(query[idx+len(contextualQuerySep):]), true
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
	// 先剥离 c++ / c# 避免同时误匹配到单字母 c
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

// isSemanticCandidateCompatible 校验语义候选是否与当前查询兼容：
// 1. 独立问题只匹配独立问题，语境化追问只匹配语境化追问，防止串台；
// 2. 防止编程语言冲突（如“用python写红黑树”误命中“用c语言写红黑树”，或“改成Java”误命中“改成C++”）。
func isSemanticCandidateCompatible(query, candidateQuestion string) bool {
	t1, f1, ctx1 := splitContextualCacheQuery(query)
	t2, f2, ctx2 := splitContextualCacheQuery(candidateQuestion)
	if ctx1 != ctx2 {
		return false
	}
	if ctx1 {
		// 语境化追问：主题部分与追问部分分别不得存在编程语言冲突
		if langTagsConflict(t1, t2) || langTagsConflict(f1, f2) {
			return false
		}
		return true
	}
	return !langTagsConflict(query, candidateQuestion)
}

// hasLanguageConflict 兼容保留的编程语言冲突检测辅助函数
func hasLanguageConflict(q1, q2 string) bool {
	return !isSemanticCandidateCompatible(q1, q2)
}
