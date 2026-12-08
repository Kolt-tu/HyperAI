package server

import (
	"regexp"
	"strings"
)

// shortFollowUps 典型的极短追问/回应，依赖上一轮上下文，不走全局问答缓存
var shortFollowUps = map[string]struct{}{
	"继续": {}, "接着说": {}, "继续写": {}, "继续说": {}, "展开说说": {}, "详细说说": {},
	"为什么": {}, "怎么改": {}, "然后呢": {}, "还有吗": {}, "举个例子": {}, "不对": {},
	"报错了": {}, "不行": {}, "好的": {}, "嗯": {}, "谢谢": {}, "再来一个": {}, "换一个": {},
	"简化一下": {}, "优化一下": {}, "加注释": {}, "写个测试": {}, "能运行吗": {}, "解释一下": {},
}

// contextAnaphoraCues 指代/修改前文的高置信特征词
var contextAnaphoraCues = []string{
	"上面", "上述", "前面", "刚才", "刚刚", "上一", "这段", "这个代码", "这份代码",
	"该函数", "这个函数", "把它", "将它", "给它", "改成", "换成", "转为", "转成",
	"翻译成", "优化一下", "重构一下", "修改一下", "改一下", "补充一下", "删掉", "去掉",
	"加上", "报错", "编译不过", "运行报错", "基于上", "在此基础上", "接着写", "继续写",
}

// isContextDependentFollowUp 判断在多轮对话窗口中，当前问题是否强依赖上文。
// 返回 false 说明当前问题语义自洽（例如同窗口里新问“用c语言写一个红黑树”），
// 可以安全命中 HyperKV 精确/语义缓存，避免上下文开关默认开启导致永远无法命中缓存。
func isContextDependentFollowUp(question string) bool {
	q := strings.ToLower(strings.TrimSpace(question))
	q = strings.TrimRight(q, "？?。!！，, ")
	if q == "" {
		return true
	}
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

// hasLanguageConflict 防止“用python写红黑树”高相似度误命中“用c语言写红黑树”
func hasLanguageConflict(q1, q2 string) bool {
	l1 := extractLangTags(q1)
	l2 := extractLangTags(q2)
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
