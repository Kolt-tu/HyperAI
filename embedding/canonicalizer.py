import re

# 中英文计算机术语规范化表（按长词优先排列）
# 严禁使用 \b：Python re 中中文字符属于 \w，导致 \brbtree\b 无法匹配 "写一个rbtree"
# 统一使用 ASCII 字母数字边界 (?<![a-z0-9])...(?![a-z0-9])
_CANONICAL_PATTERNS = [
    (re.compile(r"(?<![a-z0-9])(?:red[-_\s]?black[-_\s]?tree|rb[-_\s]?tree|rbtree)(?![a-z0-9])"), "红黑树"),
    (re.compile(r"(?<![a-z0-9])(?:b\+[-_\s]?tree|bplustree|bplus[-_\s]?tree)(?![a-z0-9])"), "b+树"),
    (re.compile(r"(?<![a-z0-9])(?:binary[-_\s]?search[-_\s]?tree|bst)(?![a-z0-9])"), "二叉搜索树"),
    (re.compile(r"(?<![a-z0-9])binary[-_\s]?tree(?![a-z0-9])"), "二叉树"),
    (re.compile(r"(?<![a-z0-9])avl[-_\s]?tree(?![a-z0-9])"), "avl树"),
    (re.compile(r"(?<![a-z0-9])(?:b[-_\s]?tree|btree)(?![a-z0-9])"), "b树"),
    (re.compile(r"(?<![a-z0-9])(?:skip[-_\s]?list|skiplist)(?![a-z0-9])"), "跳表"),
    (re.compile(r"(?<![a-z0-9])(?:hash[-_\s]?(?:map|table)|hashmap|hashtable)(?![a-z0-9])"), "哈希表"),
    (re.compile(r"(?<![a-z0-9])(?:linked[-_\s]?list|linkedlist)(?![a-z0-9])"), "链表"),
    (re.compile(r"(?<![a-z0-9])(?:prefix[-_\s]?tree|trie)(?![a-z0-9])"), "字典树"),
    (re.compile(r"(?<![a-z0-9])(?:union[-_\s]?find|unionfind|dsu)(?![a-z0-9])"), "并查集"),
    (re.compile(r"(?<![a-z0-9])segment[-_\s]?tree(?![a-z0-9])"), "线段树"),
    (re.compile(r"(?<![a-z0-9])(?:quick[-_\s]?sort|quicksort|qsort)(?![a-z0-9])"), "快速排序"),
    (re.compile(r"(?<![a-z0-9])(?:merge[-_\s]?sort|mergesort)(?![a-z0-9])"), "归并排序"),
    (re.compile(r"(?<![a-z0-9])(?:heap[-_\s]?sort|heapsort)(?![a-z0-9])"), "堆排序"),
    (re.compile(r"(?<![a-z0-9])(?:bubble[-_\s]?sort|bubblesort)(?![a-z0-9])"), "冒泡排序"),
    (re.compile(r"(?<![a-z0-9])(?:binary[-_\s]?search|bsearch)(?![a-z0-9])"), "二分查找"),
    (re.compile(r"(?<![a-z0-9])(?:topo(?:logical)?[-_\s]?sort|toposort)(?![a-z0-9])"), "拓扑排序"),
    (re.compile(r"(?<![a-z0-9])dijkstra(?![a-z0-9])"), "迪杰斯特拉最短路径"),
    (re.compile(r"(?<![a-z0-9])(?:dynamic[-_\s]?programming|dp)(?![a-z0-9])"), "动态规划"),
    (re.compile(r"(?<![a-z0-9])dfs(?![a-z0-9])"), "深度优先搜索"),
    (re.compile(r"(?<![a-z0-9])bfs(?![a-z0-9])"), "广度优先搜索"),
    (re.compile(r"(?<![a-z0-9])(?:lru[-_\s]?cache|lru(?!缓存))(?![a-z0-9])"), "lru缓存"),
    (re.compile(r"(?<![a-z0-9])(?:lfu[-_\s]?cache|lfu(?!缓存))(?![a-z0-9])"), "lfu缓存"),
    (re.compile(r"(?<![a-z0-9])(?:thread[-_\s]?pool|threadpool)(?![a-z0-9])"), "线程池"),
    (re.compile(r"(?<![a-z0-9])(?:mem(?:ory)?[-_\s]?pool|mempool)(?![a-z0-9])"), "内存池"),
    (re.compile(r"(?<![a-z0-9])(?:ring[-_\s]?buffer|ringbuffer)(?![a-z0-9])"), "环形缓冲区"),
    (re.compile(r"(?<![a-z0-9])(?:bloom[-_\s]?filter|bloomfilter)(?![a-z0-9])"), "布隆过滤器"),
    (re.compile(r"(?<![a-z0-9])consistent[-_\s]?hash(?:ing)?(?![a-z0-9])"), "一致性哈希"),
    (re.compile(r"(?<![a-z0-9])singleton(?![a-z0-9])"), "单例模式"),
    (re.compile(r"(?<![a-z0-9])producer[-_\s]?consumer(?![a-z0-9])"), "生产者消费者"),
    (re.compile(r"(?<![a-z0-9])k8s(?![a-z0-9])"), "kubernetes"),
]


def canonicalize_text(text: str) -> str:
    """在 ONNX 推理前将高频英文计算机术语/缩写规范化为中文标准术语，解决跨语言语义匹配偏低问题"""
    norm = (text or "").strip().lower()
    if not norm:
        return ""
    for pattern, repl in _CANONICAL_PATTERNS:
        norm = pattern.sub(repl, norm)
    return norm
