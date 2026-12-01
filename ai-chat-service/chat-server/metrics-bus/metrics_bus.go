package metrics_bus

import "github.com/prometheus/client_golang/prometheus"

const (
	NAMESPACE = "ai_chat"
	SUBSYSTEM = "chat_service"
)

type BusMetrics struct {
	QuestionsTotalCounter          prometheus.Counter
	KVStoreCacheHitsTotalCounter   prometheus.Counter
	KeywordsQuestionsTotalCounter  prometheus.Counter
	SensitiveQuestionsTotalCounter prometheus.Counter
	ErrQuestionsTotalCounter       prometheus.Counter
}

func NewBusMetrics(registry *prometheus.Registry) *BusMetrics {
	m := &BusMetrics{
		QuestionsTotalCounter: prometheus.NewCounter(prometheus.CounterOpts{
			Namespace:   NAMESPACE,
			Subsystem:   SUBSYSTEM,
			Name:        "questions_total",
			ConstLabels: map[string]string{"app": "ai_chat"},
			Help:        "成功完成问答并落盘的总问题数",
		}),
		KVStoreCacheHitsTotalCounter: prometheus.NewCounter(prometheus.CounterOpts{
			Namespace:   NAMESPACE,
			Subsystem:   SUBSYSTEM,
			Name:        "kvstore_cache_hits_total",
			ConstLabels: map[string]string{"app": "ai_chat"},
			Help:        "命中自研 kvstore 问答缓存的次数",
		}),
		KeywordsQuestionsTotalCounter: prometheus.NewCounter(prometheus.CounterOpts{
			Namespace:   NAMESPACE,
			Subsystem:   SUBSYSTEM,
			Name:        "keywords_questions_total",
			ConstLabels: map[string]string{"app": "ai_chat"},
			Help:        "命中技术关键词的问题总数",
		}),
		SensitiveQuestionsTotalCounter: prometheus.NewCounter(prometheus.CounterOpts{
			Namespace:   NAMESPACE,
			Subsystem:   SUBSYSTEM,
			Name:        "sensitive_questions_total",
			ConstLabels: map[string]string{"app": "ai_chat"},
			Help:        "触发敏感词拦截的问题总数",
		}),
		ErrQuestionsTotalCounter: prometheus.NewCounter(prometheus.CounterOpts{
			Namespace:   NAMESPACE,
			Subsystem:   SUBSYSTEM,
			Name:        "err_questions_total",
			ConstLabels: map[string]string{"app": "ai_chat"},
			Help:        "问答过程中发生异常的总次数",
		}),
	}
	registry.MustRegister(
		m.QuestionsTotalCounter,
		m.KVStoreCacheHitsTotalCounter,
		m.KeywordsQuestionsTotalCounter,
		m.SensitiveQuestionsTotalCounter,
		m.ErrQuestionsTotalCounter,
	)
	return m
}
