package metrics_bus

import "github.com/prometheus/client_golang/prometheus"

const (
	NAMESPACE = "flashchat"
	SUBSYSTEM = "chat_service"
)

type BusMetrics struct {
	QuestionsTotalCounter           prometheus.Counter
	KVStoreCacheHitsTotalCounter    prometheus.Counter
	SemanticCacheHitsTotalCounter   prometheus.Counter
	TokensConsumedTotalCounter      prometheus.Counter
	TokensSavedTotalCounter         prometheus.Counter
	KeywordsQuestionsTotalCounter   prometheus.Counter
	SensitiveQuestionsTotalCounter  prometheus.Counter
	ErrQuestionsTotalCounter        prometheus.Counter
}

func NewBusMetrics(registry *prometheus.Registry) *BusMetrics {
	m := &BusMetrics{
		QuestionsTotalCounter: prometheus.NewCounter(prometheus.CounterOpts{
			Namespace:   NAMESPACE,
			Subsystem:   SUBSYSTEM,
			Name:        "questions_total",
			ConstLabels: map[string]string{"app": "flashchat"},
			Help:        "成功完成问答并落盘 FlashKV 的总问题数",
		}),
		KVStoreCacheHitsTotalCounter: prometheus.NewCounter(prometheus.CounterOpts{
			Namespace:   NAMESPACE,
			Subsystem:   SUBSYSTEM,
			Name:        "exact_cache_hits_total",
			ConstLabels: map[string]string{"app": "flashchat"},
			Help:        "命中自研 FlashKV 精确问答缓存的次数",
		}),
		SemanticCacheHitsTotalCounter: prometheus.NewCounter(prometheus.CounterOpts{
			Namespace:   NAMESPACE,
			Subsystem:   SUBSYSTEM,
			Name:        "semantic_cache_hits_total",
			ConstLabels: map[string]string{"app": "flashchat"},
			Help:        "命中自研 FlashKV 近似语义向量缓存的次数",
		}),
		TokensConsumedTotalCounter: prometheus.NewCounter(prometheus.CounterOpts{
			Namespace:   NAMESPACE,
			Subsystem:   SUBSYSTEM,
			Name:        "tokens_consumed_total",
			ConstLabels: map[string]string{"app": "flashchat"},
			Help:        "公有大模型累计消耗 Token 数",
		}),
		TokensSavedTotalCounter: prometheus.NewCounter(prometheus.CounterOpts{
			Namespace:   NAMESPACE,
			Subsystem:   SUBSYSTEM,
			Name:        "tokens_saved_total",
			ConstLabels: map[string]string{"app": "flashchat"},
			Help:        "FlashKV 精确与语义缓存累计节省 Token 数",
		}),
		KeywordsQuestionsTotalCounter: prometheus.NewCounter(prometheus.CounterOpts{
			Namespace:   NAMESPACE,
			Subsystem:   SUBSYSTEM,
			Name:        "keywords_questions_total",
			ConstLabels: map[string]string{"app": "flashchat"},
			Help:        "命中技术关键词的问题总数",
		}),
		SensitiveQuestionsTotalCounter: prometheus.NewCounter(prometheus.CounterOpts{
			Namespace:   NAMESPACE,
			Subsystem:   SUBSYSTEM,
			Name:        "sensitive_questions_total",
			ConstLabels: map[string]string{"app": "flashchat"},
			Help:        "触发敏感词拦截的问题总数",
		}),
		ErrQuestionsTotalCounter: prometheus.NewCounter(prometheus.CounterOpts{
			Namespace:   NAMESPACE,
			Subsystem:   SUBSYSTEM,
			Name:        "err_questions_total",
			ConstLabels: map[string]string{"app": "flashchat"},
			Help:        "问答过程中发生异常的总次数",
		}),
	}
	registry.MustRegister(
		m.QuestionsTotalCounter,
		m.KVStoreCacheHitsTotalCounter,
		m.SemanticCacheHitsTotalCounter,
		m.TokensConsumedTotalCounter,
		m.TokensSavedTotalCounter,
		m.KeywordsQuestionsTotalCounter,
		m.SensitiveQuestionsTotalCounter,
		m.ErrQuestionsTotalCounter,
	)
	return m
}
