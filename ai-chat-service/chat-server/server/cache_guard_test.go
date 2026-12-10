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
