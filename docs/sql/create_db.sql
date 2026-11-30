CREATE DATABASE IF NOT EXISTS `ai_chat` DEFAULT CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_ai_ci;
USE `ai_chat`;

CREATE TABLE IF NOT EXISTS `chat_records` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `user_msg` text COMMENT '用户提问内容',
  `user_msg_tokens` int NOT NULL DEFAULT '0' COMMENT '用户提问 Token 数',
  `user_msg_keywords` varchar(1024) NOT NULL DEFAULT '' COMMENT '提取的关键词',
  `ai_msg` text COMMENT 'AI 回答内容',
  `ai_msg_tokens` int NOT NULL DEFAULT '0' COMMENT 'AI 回答 Token 数',
  `req_tokens` int NOT NULL DEFAULT '0' COMMENT '本次请求上下文总 Token 数',
  `create_at` bigint NOT NULL DEFAULT '0' COMMENT '创建时间戳(秒)',
  PRIMARY KEY (`id`),
  KEY `index_create_at` (`create_at` DESC)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;
