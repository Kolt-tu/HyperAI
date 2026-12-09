import os
import sys
import unittest

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from canonicalizer import canonicalize_text


class TestBilingualCSCanonicalizer(unittest.TestCase):
    def test_rbtree_variants(self):
        expected = "用c语言写一个红黑树"
        for src in [
            "用c语言写一个rbtree",
            "用c语言写一个rb-tree",
            "用c语言写一个rb_tree",
            "用c语言写一个red black tree",
            "用c语言写一个Red-Black-Tree",
        ]:
            self.assertEqual(canonicalize_text(src), expected, f"failed on: {src}")

    def test_data_structures_and_algorithms(self):
        self.assertEqual(canonicalize_text("用c语言写一个skiplist"), "用c语言写一个跳表")
        self.assertEqual(canonicalize_text("用c语言写一个hashmap"), "用c语言写一个哈希表")
        self.assertEqual(canonicalize_text("用c语言写一个quicksort"), "用c语言写一个快速排序")
        self.assertEqual(canonicalize_text("用c语言写一个LRU缓存"), "用c语言写一个lru缓存")
        self.assertEqual(canonicalize_text("用c语言写一个LRU cache"), "用c语言写一个lru缓存")
        self.assertEqual(canonicalize_text("用c语言写一个LRU"), "用c语言写一个lru缓存")
        self.assertEqual(canonicalize_text("用c语言写一个threadpool"), "用c语言写一个线程池")
        self.assertEqual(canonicalize_text("用c语言写一个bloom filter"), "用c语言写一个布隆过滤器")

    def test_ascii_boundary_safety(self):
        # 必须防止 "udp" 中的 "dp" 被误替换成 "动态规划"
        self.assertEqual(canonicalize_text("用c语言写一个udp服务器"), "用c语言写一个udp服务器")
        # 必须防止 "avl树" 被误替换成 "红黑树"
        self.assertEqual(canonicalize_text("用c语言写一个avl树"), "用c语言写一个avl树")
        # "b+tree" 优先匹配 "b+树" 而不是被拆成 "b树"
        self.assertEqual(canonicalize_text("用c语言写一个b+tree"), "用c语言写一个b+树")
        # "binary search tree" 优先匹配 "二叉搜索树" 而不是 "二叉树"
        self.assertEqual(canonicalize_text("用c语言实现binary search tree"), "用c语言实现二叉搜索树")


if __name__ == "__main__":
    unittest.main()
