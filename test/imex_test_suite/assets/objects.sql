-- 供 list/show/compare 对象类子命令使用的 MySQL 库对象
-- 仅灌入 MySQL 侧的 ob_exc_src 库
USE ob_exc_src;

DROP VIEW IF EXISTS v_active_users;
DROP TRIGGER IF EXISTS trg_users_ai;
DROP PROCEDURE IF EXISTS proc_count_users;
DROP FUNCTION IF EXISTS fn_user_age;
DROP EVENT IF EXISTS evt_touch;

CREATE VIEW v_active_users AS
  SELECT id, user_name, balance FROM users WHERE is_active = 1;

DELIMITER //
CREATE PROCEDURE proc_count_users(OUT total INT)
BEGIN
  SELECT COUNT(*) INTO total FROM users;
END//
CREATE FUNCTION fn_user_age(uid BIGINT) RETURNS INT DETERMINISTIC
BEGIN
  DECLARE a INT;
  SELECT age INTO a FROM users WHERE id = uid;
  RETURN a;
END//
CREATE TRIGGER trg_users_ai AFTER INSERT ON users FOR EACH ROW
  SET @imex_last_insert = NEW.id//
DELIMITER ;

CREATE EVENT evt_touch ON SCHEDULE EVERY 1 DAY DO SET @imex_evt = NOW();
