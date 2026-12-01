package vector

import (
	"ai-chat-service/pkg/config"
	"ai-chat-service/pkg/log"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type VectorDoc struct {
	ID       int64  `json:"id"`
	UserMsg  string `json:"user_msg"`
	Keywords string `json:"keywords"`
}

type SearchHit struct {
	ID       int64   `json:"id"`
	Distance float64 `json:"distance"`
	UserMsg  string  `json:"user_msg"`
	Keywords string  `json:"keywords"`
}

type ZillizClient struct {
	endpoint   string
	token      string
	collection string
	httpClient *http.Client
}

var client *ZillizClient

func InitZilliz(cnf *config.Config) {
	endpoint := strings.TrimRight(strings.TrimSpace(cnf.VectorDB.Url), "/")
	if endpoint == "" {
		log.Info("vectorDB.url 为空，跳过云向量库初始化")
		return
	}
	token := strings.TrimSpace(cnf.VectorDB.Token)
	if token == "" && cnf.VectorDB.Username != "" {
		token = cnf.VectorDB.Username + ":" + cnf.VectorDB.Pwd
	}
	col := cnf.VectorDB.Collection
	if col == "" {
		col = "chat_records"
	}
	timeout := cnf.VectorDB.Timeout
	if timeout <= 0 {
		timeout = 10
	}

	c := &ZillizClient{
		endpoint:   endpoint,
		token:      token,
		collection: col,
		httpClient: &http.Client{Timeout: time.Duration(timeout) * time.Second},
	}
	if err := c.EnsureCollection(context.Background()); err != nil {
		log.Error("Zilliz 云向量库初始化失败（已自动降级跳过）: ", err)
		return
	}
	client = c
	log.InfoF("Zilliz 云向量库已就绪: %s (Collection: %s)", endpoint, col)
}

func GetClient() *ZillizClient {
	return client
}

type apiResp struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

func (c *ZillizClient) post(ctx context.Context, path string, payload any) (*apiResp, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.token)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	var out apiResp
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("zilliz http %d invalid json: %s", resp.StatusCode, string(raw))
	}
	if out.Code != 0 {
		return &out, fmt.Errorf("zilliz api error code=%d msg=%s", out.Code, out.Message)
	}
	return &out, nil
}

func (c *ZillizClient) EnsureCollection(ctx context.Context) error {
	resp, err := c.post(ctx, "/v2/vectordb/collections/has", map[string]any{
		"collectionName": c.collection,
	})
	if err != nil {
		return err
	}
	var hasData struct {
		Has bool `json:"has"`
	}
	if err := json.Unmarshal(resp.Data, &hasData); err == nil && hasData.Has {
		return nil
	}

	createPayload := map[string]any{
		"collectionName": c.collection,
		"schema": map[string]any{
			"autoID":             false,
			"enableDynamicField": true,
			"fields": []map[string]any{
				{"fieldName": "id", "dataType": "Int64", "isPrimary": true},
				{
					"fieldName": "user_msg",
					"dataType":  "VarChar",
					"elementTypeParams": map[string]any{
						"max_length":      4096,
						"enable_analyzer": true,
						"analyzer_params": map[string]any{"type": "chinese"},
					},
				},
				{
					"fieldName": "keywords",
					"dataType":  "VarChar",
					"elementTypeParams": map[string]any{
						"max_length": 1024,
					},
				},
				{"fieldName": "sparse_vector", "dataType": "SparseFloatVector"},
			},
			"functions": []map[string]any{
				{
					"name":             "user_msg_bm25",
					"type":             "BM25",
					"inputFieldNames":  []string{"user_msg"},
					"outputFieldNames": []string{"sparse_vector"},
				},
			},
		},
		"indexParams": []map[string]any{
			{
				"fieldName":  "sparse_vector",
				"indexName":  "idx_sparse_bm25",
				"metricType": "BM25",
				"indexType":  "SPARSE_INVERTED_INDEX",
			},
		},
	}
	_, err = c.post(ctx, "/v2/vectordb/collections/create", createPayload)
	return err
}

func (c *ZillizClient) Upsert(ctx context.Context, docs []VectorDoc) error {
	if c == nil || len(docs) == 0 {
		return nil
	}
	_, err := c.post(ctx, "/v2/vectordb/entities/upsert", map[string]any{
		"collectionName": c.collection,
		"data":           docs,
	})
	return err
}

func (c *ZillizClient) Search(ctx context.Context, query string, limit int) ([]SearchHit, error) {
	if c == nil {
		return nil, nil
	}
	if limit <= 0 {
		limit = 3
	}
	resp, err := c.post(ctx, "/v2/vectordb/entities/search", map[string]any{
		"collectionName": c.collection,
		"annsField":      "sparse_vector",
		"data":           []string{query},
		"limit":          limit,
		"outputFields":   []string{"id", "user_msg", "keywords"},
	})
	if err != nil {
		return nil, err
	}
	var hits []SearchHit
	if err := json.Unmarshal(resp.Data, &hits); err != nil {
		return nil, err
	}
	return hits, nil
}
