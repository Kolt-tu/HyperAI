package mysql

import (
	"ai-chat-service/pkg/config"
	"database/sql"
	"fmt"
	"time"

	_ "github.com/go-sql-driver/mysql"
)

var db *sql.DB

func InitMysql(cnf *config.Config) {
	if cnf.Mysql.DSN == "" {
		panic("MySQL DSN 不能为空")
	}
	var err error
	db, err = sql.Open("mysql", cnf.Mysql.DSN)
	if err != nil {
		panic(err)
	}
	db.SetMaxOpenConns(cnf.Mysql.MaxOpenConn)
	db.SetMaxIdleConns(cnf.Mysql.MaxIdleConn)
	db.SetConnMaxLifetime(time.Second * time.Duration(cnf.Mysql.MaxLifeTime))
	if err = db.Ping(); err != nil {
		panic(fmt.Errorf("mysql ping failed: %w", err))
	}
}

func GetDB() *sql.DB {
	return db
}
