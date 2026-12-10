package server

import (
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
