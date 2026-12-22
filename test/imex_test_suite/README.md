# imex 测试套件

把 MySQL 全命令全子命令测试与 MySQL×OceanBase 跨引擎异常测试整理成一套可直接运行的脚本与用例清单，基于 v0.95.0 实跑验证：**167 条用例，0 panic，0 预期不符**。

## 目录结构

```
imex_test_suite/
├── run.sh                  # 一键入口（准备环境 + 执行 + 汇总）
├── setup.sh                # 环境准备：建库、灌 seed、建库对象（可重复执行）
├── config.sh               # 统一配置（二进制路径、两端连接参数）
├── testcases.md            # 167 条用例清单（人类可读）
├── testcases.tsv           # 167 条用例清单（TSV，可导入表格）
├── assets/
│   ├── seed.sql            # 两端一致数据（users 8 行 / orders 7 行，含中文/NULL/DECIMAL）
│   ├── objects.sql         # MySQL 视图/过程/函数/触发器/事件
│   └── UserMapper.xml      # sqlfuzz 测试 mapper
├── cases/
│   ├── 01_mysql_all_commands.sh     # 82 条：全命令全子命令 + 异常路径
│   ├── 02_mysql_aliases_options.sh  # 46 条：全别名 + 关键选项组合
│   ├── 03_mysql_ob_exception.sh     # 28 条：跨引擎功能一致 + 两端异常输入
│   └── 04_mysql_ob_deep.sh          # 11 条：DML 事务 + 篡改归因 + 大小账号分层采样
├── results/                # 运行时生成：结果 TSV 与逐条 .out 输出
└── expected/               # v0.95.0 基线结果 TSV（4 份）
```

## 直接跑

```bash
cd /workspace/imex_test_suite

bash run.sh              # 全部 167 条（准备环境 → 4 组测试 → 汇总）
bash run.sh mysql        # 仅 MySQL 的 128 条，不需要 OceanBase
bash run.sh ob           # 仅 MySQL×OB 的 39 条跨引擎用例
bash run.sh summary      # 仅汇总已有结果
bash run.sh clean        # 清理 results/ 下的运行产物
bash run.sh cases/01_mysql_all_commands.sh   # 只跑指定脚本
```

也可以分步执行：

```bash
bash setup.sh                    # 或 bash setup.sh --mysql-only
bash cases/01_mysql_all_commands.sh
bash cases/02_mysql_aliases_options.sh
bash cases/03_mysql_ob_exception.sh
bash cases/04_mysql_ob_deep.sh
bash run.sh summary
```

## 前置条件

| 项 | 默认值 | 说明 |
|---|---|---|
| imex 二进制 | `/workspace/imex/bin/imex` | 可用 `IME=/path/to/imex bash run.sh` 覆盖 |
| MySQL 容器 | `imex-mysql8` | `127.0.0.1:3306`，`root/secret` |
| OceanBase | `imex-ob` | `127.0.0.1:2881`，业务租户 `root@test/secret` |
| 客户端 | 宿主机 `mysql` | 使用 `--default-character-set=utf8mb4` 灌数据 |

所有连接参数、库名、二进制路径都集中在 `config.sh`，也可通过环境变量覆盖，例如：

```bash
IME=/workspace/imex/bin/imex MY_PASS=secret OB_PASS=secret bash run.sh
```

`setup.sh` 会自动启动容器、在 OB 空密码时设置 `OB_PASS`、重建 `ob_exc_src`/`ob_exc_dst` 并灌入一致数据，**每次运行都从干净基线开始**。

## 结果判定

- 逐条结果：`results/results_*.tsv`，字段 `section / case / expect / exit / panic / outfile`
- 原始输出：`results/out/*.out`
- `run.sh` 末尾自动汇总用例数、PANIC 数、预期不符数；有任一异常时整体退出码为 1
- 退出码契约：`0` 成功、`1` 运行时错误、`2` 用法错误、`3` 差异门禁

## 已知环境注意点

1. **OB 容器 IP 漂移**：容器重启后 IP 可能从 `172.17.0.2` 变为其他值，而 OB 集群配置写死旧 IP 导致 observer 起不来。`setup.sh` 会给出补齐 IP 别名的提示命令。
2. **中文编码**：严禁通过 `docker exec -i ... mysql` 灌中文 seed（会双重编码导致假 DIFFER）；本套件统一用宿主机 `mysql --default-character-set=utf8mb4`。
3. **离线命令不支持 `--log-level`**：`encrypt`、`compare catalog/profile`、`sqlfuzz rpt/cmp` 等无连接命令不接受该 flag，用例中已按实际契约处理。
