package metrics_app

import (
	"runtime"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

const (
	NAMESPACE = "ai_chat"
	SUBSYSTEM = "chat_service"
)

type StreamMiddleware struct {
	handlerCounter  *prometheus.CounterVec
	handlerDuration *prometheus.SummaryVec
	handlerAtHour   *prometheus.HistogramVec
}

func NewStreamMiddleware(registry *prometheus.Registry) *StreamMiddleware {
	counter := prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace:   NAMESPACE,
		Subsystem:   SUBSYSTEM,
		Name:        "requests_total",
		ConstLabels: map[string]string{"app": "ai_chat"},
		Help:        "累计 zRPC 流式请求次数",
	}, []string{"full_method"})

	gauge := prometheus.NewGaugeFunc(prometheus.GaugeOpts{
		Namespace:   NAMESPACE,
		Subsystem:   SUBSYSTEM,
		Name:        "curr_num_goroutine",
		ConstLabels: map[string]string{"app": "ai_chat"},
		Help:        "当前存在的 Goroutine 数量",
	}, func() float64 {
		return float64(runtime.NumGoroutine())
	})

	histogram := prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Namespace:   NAMESPACE,
		Subsystem:   SUBSYSTEM,
		Name:        "request_hour",
		ConstLabels: map[string]string{"app": "ai_chat"},
		Help:        "请求发生在一天中的小时分布",
		Buckets:     []float64{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23},
	}, []string{"full_method"})

	summary := prometheus.NewSummaryVec(prometheus.SummaryOpts{
		Namespace:   NAMESPACE,
		Subsystem:   SUBSYSTEM,
		Name:        "request_duration_ms",
		ConstLabels: map[string]string{"app": "ai_chat"},
		Help:        "请求耗时分布（毫秒，含 P50/P90/P99）",
		Objectives:  map[float64]float64{0.5: 0.01, 0.9: 0.01, 0.99: 0.01},
	}, []string{"full_method"})

	registry.MustRegister(counter, gauge, histogram, summary)
	return &StreamMiddleware{
		handlerCounter:  counter,
		handlerDuration: summary,
		handlerAtHour:   histogram,
	}
}

// Record 统计单次 zRPC 流式请求调用次数、小时分布与耗时
func (s *StreamMiddleware) Record(fullMethod string, fn func() error) error {
	label := prometheus.Labels{"full_method": fullMethod}
	s.handlerCounter.With(label).Inc()
	s.handlerAtHour.With(label).Observe(float64(time.Now().Hour()))
	start := time.Now()
	defer func() {
		s.handlerDuration.With(label).Observe(float64(time.Since(start).Milliseconds()))
	}()
	return fn()
}
