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
			t.Errorf("expected standalone question %q to allow cache", q)
		}
	}

	followUps := []string{
		"继续",
		"优化一下",
		"把它改成C++版本",
		"上面的代码编译不过怎么改",
		"刚才的红黑树加上删除节点功能",
		"解释一下这个函数",
		"为什么？",
	}
	for _, q := range followUps {
		if !isContextDependentFollowUp(q) {
			t.Errorf("expected follow-up %q to skip cache", q)
		}
	}
}

func TestHasLanguageConflict(t *testing.T) {
	if !hasLanguageConflict("给我写个c语言的红黑树", "用python写一个红黑树") {
		t.Error("expected conflict between C and Python")
	}
	if !hasLanguageConflict("用c++写红黑树", "给我写个c语言的红黑树") {
		t.Error("expected conflict between C++ and C")
	}
	if hasLanguageConflict("给我写个c语言的红黑树", "用C语言实现红黑树") {
		t.Error("expected C and C to match without conflict")
	}
	if hasLanguageConflict("介绍一下红黑树", "红黑树是什么原理") {
		t.Error("expected language-neutral questions to have no conflict")
	}
}
