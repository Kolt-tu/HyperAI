package data

import (
	"database/sql"
	"strings"
)

type IChatRecordsData interface {
	Add(record *ChatRecord) error
	GetById(id int64) (*ChatRecord, error)
}

type ChatRecord struct {
	ID              int64    `json:"id"`
	UserMsg         string   `json:"user_msg"`
	UserMsgTokens   int      `json:"user_msg_tokens"`
	UserMsgKeywords []string `json:"user_msg_keywords"`
	AIMsg           string   `json:"ai_msg"`
	AIMsgTokens     int      `json:"ai_msg_tokens"`
	ReqTokens       int      `json:"req_tokens"`
	CreateAt        int64    `json:"create_at"`
}

type chatRecordsData struct {
	db *sql.DB
}

func NewChatRecordsData(db *sql.DB) IChatRecordsData {
	return &chatRecordsData{db: db}
}

func (d *chatRecordsData) Add(cr *ChatRecord) error {
	const sqlStr = `INSERT INTO chat_records
		(user_msg, user_msg_tokens, user_msg_keywords, ai_msg, ai_msg_tokens, req_tokens, create_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`
	res, err := d.db.Exec(
		sqlStr,
		cr.UserMsg, cr.UserMsgTokens, strings.Join(cr.UserMsgKeywords, ","),
		cr.AIMsg, cr.AIMsgTokens, cr.ReqTokens, cr.CreateAt,
	)
	if err != nil {
		return err
	}
	cr.ID, _ = res.LastInsertId()
	return nil
}

func (d *chatRecordsData) GetById(id int64) (*ChatRecord, error) {
	const sqlStr = `SELECT id, user_msg, user_msg_tokens, user_msg_keywords, ai_msg, ai_msg_tokens, req_tokens, create_at
		FROM chat_records WHERE id = ?`
	cr := &ChatRecord{}
	var keywords string
	err := d.db.QueryRow(sqlStr, id).Scan(
		&cr.ID, &cr.UserMsg, &cr.UserMsgTokens, &keywords,
		&cr.AIMsg, &cr.AIMsgTokens, &cr.ReqTokens, &cr.CreateAt,
	)
	if err != nil {
		return nil, err
	}
	if keywords != "" {
		cr.UserMsgKeywords = strings.Split(keywords, ",")
	}
	return cr, nil
}
