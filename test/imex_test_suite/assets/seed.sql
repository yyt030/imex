CREATE TABLE users (
  id          BIGINT PRIMARY KEY,
  user_name   VARCHAR(64) NOT NULL,
  email       VARCHAR(128) DEFAULT NULL,
  age         INT DEFAULT NULL,
  balance     DECIMAL(12,2) DEFAULT 0.00,
  is_active   TINYINT(1) DEFAULT 1,
  created_at  DATETIME DEFAULT NULL,
  bio         TEXT,
  CONSTRAINT uq_users_email UNIQUE (email)
);
CREATE TABLE orders (
  id          BIGINT PRIMARY KEY,
  user_id     BIGINT NOT NULL,
  amount      DECIMAL(12,2) NOT NULL,
  status      VARCHAR(16) NOT NULL,
  note        VARCHAR(255) DEFAULT NULL,
  created_at  DATETIME DEFAULT NULL,
  KEY idx_orders_user (user_id)
);
INSERT INTO users (id, user_name, email, age, balance, is_active, created_at, bio) VALUES
 (1, 'alice',   'alice@example.com',   31, 12500.50, 1, '2024-01-05 09:30:00', 'hello world'),
 (2, 'bob',     'bob@example.com',     28,  3200.00, 1, '2024-02-11 14:22:10', NULL),
 (3, 'carol',   'carol@example.com',   45, 98765.43, 0, '2024-03-19 08:00:00', 'multi line'),
 (4, 'dave',    NULL,                  36,     0.00, 1, NULL,                   'no email'),
 (5, 'eve',     'eve@example.com',     NULL, 789.99, 1, '2024-05-01 17:45:30', '特殊字符 中文'),
 (6, 'frank',   'frank@example.com',   52, 4321.10, 0, '2024-06-30 23:59:59', 'tab here'),
 (7, 'grace',   'grace@example.com',   24,  999.00, 1, '2025-01-01 00:00:00', NULL),
 (8, 'heidi',   'heidi@example.com',   33, 15600.75, 1, '2025-02-14 11:11:11', 'comma quote and single');
INSERT INTO orders (id, user_id, amount, status, note, created_at) VALUES
 (1001, 1, 299.00,  'PAID',      'first order',      '2024-01-06 10:00:00'),
 (1002, 1, 1280.50, 'SHIPPED',   NULL,               '2024-01-20 16:30:00'),
 (1003, 2, 59.90,   'PAID',      'small',            '2024-02-12 09:15:00'),
 (1004, 3, 8999.00, 'CANCELLED', 'refunded',         '2024-03-20 12:00:00'),
 (1005, 5, 45.00,   'PAID',      NULL,               '2024-05-02 08:05:00'),
 (1006, 8, 720.30,  'PENDING',   'awaiting payment', '2025-02-15 13:45:00'),
 (1007, 1, 15.00,   'PAID',      NULL,               '2025-03-01 07:20:00');
