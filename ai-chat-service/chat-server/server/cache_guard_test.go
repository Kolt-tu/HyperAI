package server

import "testing"

func TestIsContextDependentFollowUp(t *testing.T) {
	standalone := []string{
		"给我写个c语言的红黑树",
		"用c语言写一个红黑树",
		"用C语言实现红黑树",
		"介绍一下哈工大",
		"你好",
		"什么是跳表",
	}
	for _, q := range standalone {
		if isContextDependentFollowUp(q) {
			t.Errorf("expected standalone question %q to be standalone", q)
		}
	}

	followUps := []string{
		"优化一下",
		"把它改成C++版本",
		"刚才的红黑树加上删除节点功能",
		"解释一下这个函数",
		"为什么？",
		"它的时间复杂度是多少",
	}
	for _, q := range followUps {
		if !isContextDependentFollowUp(q) {
			t.Errorf("expected follow-up %q to be context-dependent", q)
		}
		if isNonCacheableFollowUp(q) {
			t.Errorf("expected contextual follow-up %q to still be cacheable via stitched query", q)
		}
	}

	nonCacheable := []string{
		"继续",
		"换一个",
		"重新生成",
		"上面的代码编译不过怎么改",
	}
	for _, q := range nonCacheable {
		if !isNonCacheableFollowUp(q) {
			t.Errorf("expected %q to skip cache", q)
		}
	}
}

func TestSemanticCandidateCompatibility(t *testing.T) {
	if isSemanticCandidateCompatible("给我写个c语言的红黑树", "用python写一个红黑树") {
		t.Error("expected conflict between C and Python")
	}
	if isSemanticCandidateCompatible("用c++写红黑树", "给我写个c语言的红黑树") {
		t.Error("expected conflict between C++ and C")
	}
	if !isSemanticCandidateCompatible("给我写个c语言的红黑树", "用C语言实现红黑树") {
		t.Error("expected C and C to match without conflict")
	}
	if !isSemanticCandidateCompatible("介绍一下红黑树", "红黑树是什么原理") {
		t.Error("expected language-neutral questions to have no conflict")
	}

	// 语境化追问兼容性测试
	qCtx1 := buildContextualCacheQuery("给我写个c语言的红黑树", "把它改成c++版本")
	qCtx2 := buildContextualCacheQuery("用c语言写一个红黑树", "换成C++实现")
	qCtxJava := buildContextualCacheQuery("用c语言写一个红黑树", "换成Java实现")
	if !isSemanticCandidateCompatible(qCtx1, qCtx2) {
		t.Error("expected same-topic same-target-language contextual follow-ups to be compatible")
	}
	if isSemanticCandidateCompatible(qCtx1, qCtxJava) {
		t.Error("expected C++ vs Java contextual follow-ups to conflict")
	}
	if isSemanticCandidateCompatible(qCtx1, "给我写个c语言的红黑树") {
		t.Error("expected contextual follow-up not to match standalone question")
	}
}
