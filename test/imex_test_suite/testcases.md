# imex 测试用例清单

共 **167** 条用例，与 4 个脚本逐条对应。`expect` 为预期退出码/门禁，`exit` 为 v0.95.0 实跑基线。

退出码约定：`0` 成功 / `1` 运行时错误 / `2` 用法错误 / `3` 差异门禁。

| 脚本 | 环境 | 用例数 | 覆盖 |
|---|---|---:|---|
| `01_mysql_all_commands.sh` | MySQL 8.0 | 82 | MySQL 全命令全子命令 |
| `02_mysql_aliases_options.sh` | MySQL 8.0 | 46 | MySQL 别名与关键选项 |
| `03_mysql_ob_exception.sh` | MySQL 8.0 × OceanBase | 28 | 跨引擎异常输入与一致性 |
| `04_mysql_ob_deep.sh` | MySQL 8.0 × OceanBase | 11 | 跨引擎深度对比 |

---

## MySQL 全命令全子命令（`01_mysql_all_commands.sh`）

环境：MySQL 8.0；共 82 条。

| # | 分组 | 用例 | 预期 | 基线 exit |
|---:|---|---|---|---:|
| 1 | version | version 正常 | exit0 | 0 |
| 2 | version | version 异常-多余flag | exit2 | 2 |
| 3 | help | help 正常 | exit0 | 0 |
| 4 | help | help export | exit0 | 0 |
| 5 | encrypt | encrypt 正常-加密密码 | exit0 | 0 |
| 6 | encrypt | encrypt 异常-无IMEX_KEY | exit1 | 1 |
| 7 | encrypt | encrypt 异常-未知flag | exit2 | 2 |
| 8 | catalog | catalog 父命令无子命令 | exit2 | 2 |
| 9 | catalog | catalog snapshot 正常 | exit0 | 0 |
| 10 | catalog | catalog snapshot 无-D | exit0 | 0 |
| 11 | export | export del 正常 | exit0 | 0 |
| 12 | export | export sql 正常 | exit0 | 0 |
| 13 | export | export parquet 正常 | exit0 | 0 |
| 14 | export | export --query 正常 | exit0 | 0 |
| 15 | export | export 缺-o | exit2 | 2 |
| 16 | export | export 缺-E | exit2 | 2 |
| 17 | export | export 坏format | exit2 | 2 |
| 18 | import | import del 正常 | exit0 | 0 |
| 19 | import | import 缺-i | exit2 | 2 |
| 20 | import | import 缺-E | exit2 | 2 |
| 21 | import | import 不存在文件 | exit1 | 1 |
| 22 | exec | exec SELECT 正常 | exit0 | 0 |
| 23 | exec | exec -f 文件正常 | exit0 | 0 |
| 24 | exec | exec 缺-E | exit2 | 2 |
| 25 | exec | exec 错误SQL | exit1 | 1 |
| 26 | profile | profile 正常 | exit0 | 0 |
| 27 | profile | profile 缺-t | exit2 | 2 |
| 28 | profile | profile 缺-E | exit2 | 2 |
| 29 | list | list databases 正常 | exit0 | 0 |
| 30 | list | list schemas 正常 | exit0 | 0 |
| 31 | list | list tables 正常 | exit0 | 0 |
| 32 | list | list views 正常 | exit0 | 0 |
| 33 | list | list columns 正常 | exit0 | 0 |
| 34 | list | list indexes 正常 | exit0 | 0 |
| 35 | list | list triggers 正常 | exit0 | 0 |
| 36 | list | list procedures 正常 | exit0 | 0 |
| 37 | list | list events 正常 | exit0 | 0 |
| 38 | list | list functions 正常 | exit0 | 0 |
| 39 | list | list tables 缺-E | exit2 | 2 |
| 40 | list | list columns 缺-t | exit2 | 2 |
| 41 | list | list 未知对象 | exit2 | 2 |
| 42 | show | show schema 正常 | exit0 | 0 |
| 43 | show | show table 正常 | exit0 | 0 |
| 44 | show | show view 正常 | exit0 | 0 |
| 45 | show | show procedure 正常 | exit0 | 0 |
| 46 | show | show function 正常 | exit0 | 0 |
| 47 | show | show trigger 正常 | exit0 | 0 |
| 48 | show | show event 正常 | exit0 | 0 |
| 49 | show | show table 不存在对象 | exit1 | 1 |
| 50 | show | show table 缺-E | exit2 | 2 |
| 51 | compare | compare data 相同 | exit0 | 0 |
| 52 | compare | compare table 相同 | exit0 | 0 |
| 53 | compare | compare schema 相同 | exit0 | 0 |
| 54 | compare | compare view 相同 | exit0 | 0 |
| 55 | compare | compare trigger 相同 | exit0 | 0 |
| 56 | compare | compare procedure 相同 | exit0 | 0 |
| 57 | compare | compare function 相同 | exit0 | 0 |
| 58 | compare | compare event 相同 | exit0 | 0 |
| 59 | compare | compare catalog 相同 | exit0 | 0 |
| 60 | compare | compare profile 相同 | exit0 | 0 |
| 61 | compare | compare variables 同实例 | exit0 | 0 |
| 62 | compare | compare data 缺--to-database | exit2 | 2 |
| 63 | compare | compare catalog 缺文件 | exit1 | 1 |
| 64 | sqlfuzz | sqlfuzz sample 正常 | exit0 | 0 |
| 65 | sqlfuzz | sqlfuzz gen 正常 | exit0 | 0 |
| 66 | sqlfuzz | sqlfuzz run 正常 | exit0 | 0 |
| 67 | sqlfuzz | sqlfuzz run 目标端正常 | exit0 | 0 |
| 68 | sqlfuzz | sqlfuzz cmp 相同 | exit0 | 0 |
| 69 | sqlfuzz | sqlfuzz rpt 正常 | exit0 | 0 |
| 70 | sqlfuzz | sqlfuzz baseline 相同 | exit0 | 0 |
| 71 | sqlfuzz | sqlfuzz gen 缺--xml | exit2 | 2 |
| 72 | sqlfuzz | sqlfuzz run 缺--sql-dir | exit2 | 2 |
| 73 | sqlfuzz | sqlfuzz cmp 坏报告 | exit1 | 1 |
| 74 | helpall | imex --help | exit0 | 0 |
| 75 | helpall | imex -h | exit0 | 0 |
| 76 | helpall | imex 无参数 | exit0 | 0 |
| 77 | helpall | imex 未知命令 | exit2 | 2 |
| 78 | helpall | imex --version | exit2 | 2 |
| 79 | helpall | imex --error-stack version | exit0 | 0 |
| 80 | helpall | imex --no-sql-tag version | exit0 | 0 |
| 81 | helpall | imex --echo-sql-values version | exit0 | 0 |
| 82 | helpall | imex version --bogus-global | exit2 | 2 |

## MySQL 别名与关键选项（`02_mysql_aliases_options.sh`）

环境：MySQL 8.0；共 46 条。

| # | 分组 | 用例 | 预期 | 基线 exit |
|---:|---|---|---|---:|
| 1 | alias | exp 别名 | exit0 | 0 |
| 2 | alias | imp 别名 | exit0 | 0 |
| 3 | alias | cmp 别名 | exit0 | 0 |
| 4 | alias | list col 别名 | exit0 | 0 |
| 5 | alias | list dbs 别名 | exit0 | 0 |
| 6 | alias | list evt 别名 | exit0 | 0 |
| 7 | alias | list func 别名 | exit0 | 0 |
| 8 | alias | list idx 别名 | exit0 | 0 |
| 9 | alias | list proc 别名 | exit0 | 0 |
| 10 | alias | list sche 别名 | exit0 | 0 |
| 11 | alias | list tab 别名 | exit0 | 0 |
| 12 | alias | list trg 别名 | exit0 | 0 |
| 13 | alias | show evt 别名 | exit0 | 0 |
| 14 | alias | show func 别名 | exit0 | 0 |
| 15 | alias | show proc 别名 | exit0 | 0 |
| 16 | alias | show sche 别名 | exit0 | 0 |
| 17 | alias | show tab 别名 | exit0 | 0 |
| 18 | alias | show trg 别名 | exit0 | 0 |
| 19 | alias | catalog snap 别名 | exit0 | 0 |
| 20 | alias | compare cat 别名 | exit0 | 0 |
| 21 | alias | compare prof 别名 | exit0 | 0 |
| 22 | alias | compare evt 别名 | exit0 | 0 |
| 23 | alias | compare func 别名 | exit0 | 0 |
| 24 | alias | compare proc 别名 | exit0 | 0 |
| 25 | alias | compare sche 别名 | exit0 | 0 |
| 26 | alias | compare tab 别名 | exit0 | 0 |
| 27 | alias | compare trg 别名 | exit0 | 0 |
| 28 | alias | compare vars 别名 | exit0 | 0 |
| 29 | alias | sqlfuzz samp 别名 | exit0 | 0 |
| 30 | alias | sqlfuzz gen 别名 | exit0 | 0 |
| 31 | alias | sqlfuzz run 正常 | exit0 | 0 |
| 32 | alias | sqlfuzz cmp 别名 | exit0 | 0 |
| 33 | alias | sqlfuzz rpt 别名 | exit0 | 0 |
| 34 | alias | sqlfuzz bl 别名 | exit0 | 0 |
| 35 | opts | export --compress zstd | exit0 | 0 |
| 36 | opts | export --threads 2 | exit0 | 0 |
| 37 | opts | export -f sql --extended-insert | exit0 | 0 |
| 38 | opts | export --no-overwrite 重复 | exit1 | 1 |
| 39 | opts | import -M insert_update | exit0 | 0 |
| 40 | opts | import -M replace | exit0 | 0 |
| 41 | opts | import --row-count 2 | exit0 | 0 |
| 42 | opts | import --format sql | exit0 | 0 |
| 43 | opts | exec --output 文件 | exit0 | 0 |
| 44 | opts | profile --sample-rows 3 | exit0 | 0 |
| 45 | opts | compare data --fail-on-diff 相同 | exit0 | 0 |
| 46 | opts | sqlfuzz rpt --fail-on-diff 相同 | exit0 | 0 |

## 跨引擎异常输入与一致性（`03_mysql_ob_exception.sh`）

环境：MySQL 8.0 × OceanBase；共 28 条。

| # | 分组 | 用例 | 预期 | 基线 exit |
|---:|---|---|---|---:|
| 1 | A-consistency | baseline users MySQL vs OB 一致 | exit0-MATCH | 0 |
| 2 | A-consistency | baseline orders MySQL vs OB 一致 | exit0-MATCH | 0 |
| 3 | A-consistency | baseline OB侧篡改balance -> DIFFER门禁 | exit3-DIFFER | 3 |
| 4 | A-consistency | sample MySQL users/orders | exit0 | 0 |
| 5 | A-consistency | sample OB users/orders | exit0 | 0 |
| 6 | A-consistency | gen 离线生成SQL(seed=42) | exit0 | 0 |
| 7 | A-consistency | run MySQL 源端 | exit0 | 0 |
| 8 | A-consistency | run OB 目标端 | exit0 | 0 |
| 9 | A-consistency | cmp MySQL vs OB 一致样本 | exit0 | 0 |
| 10 | A-consistency | cmp 注入结果差异 -> DIFFER门禁 | exit3-DIFFER | 3 |
| 11 | B-mysql-abuse | sample 缺 -E/-D -> exit2 | exit2 | 2 |
| 12 | B-mysql-abuse | gen 缺 --xml/--out-dir -> exit2 | exit2 | 2 |
| 13 | B-mysql-abuse | run 缺 --sql-dir/--report -> exit2 | exit2 | 2 |
| 14 | B-mysql-abuse | sample 错误端口 -> exit1 | exit1 | 1 |
| 15 | B-mysql-abuse | sample 错误密码 -> exit1 | exit1 | 1 |
| 16 | B-mysql-abuse | sample --engine bogus -> exit2 | exit2 | 2 |
| 17 | B-mysql-abuse | sample --sample-rows 0 -> exit2 | exit2 | 2 |
| 18 | B-mysql-abuse | sample 不存在表 -> exit1 | exit1 | 1 |
| 19 | C-ob-abuse | OB sample 缺 -E -> exit2 | exit2 | 2 |
| 20 | C-ob-abuse | OB sample 错误端口 -> exit1 | exit1 | 1 |
| 21 | C-ob-abuse | OB sample 错误密码 -> exit1 | exit1 | 1 |
| 22 | C-ob-abuse | OB sample 不存在表 -> exit1 | exit1 | 1 |
| 23 | C-ob-abuse | OB sample --default-charset bogus -> exit2 | exit2 | 2 |
| 24 | D-offline-abuse | gen 坏XML -> exit1 | exit1 | 1 |
| 25 | D-offline-abuse | cmp 坏JSONL -> exit1 | exit1 | 1 |
| 26 | D-offline-abuse | cmp 报告文件不存在 -> exit1 | exit1 | 1 |
| 27 | D-offline-abuse | rpt 空目录 -> exit1 | exit1 | 1 |
| 28 | D-offline-abuse | rpt --output与--markdown同路径 -> exit2 | exit2 | 2 |

## 跨引擎深度对比（`04_mysql_ob_deep.sh`）

环境：MySQL 8.0 × OceanBase；共 11 条。

| # | 分组 | 用例 | 预期 | 基线 exit |
|---:|---|---|---|---:|
| 1 | E-dml-txn | DML默认回滚 run MySQL | exit0 | 0 |
| 2 | E-dml-txn | DML默认回滚 run OB | exit0 | 0 |
| 3 | E-dml-txn | 默认回滚两端零污染 | exit0-rows-unchanged | 0 |
| 4 | E-dml-txn | DML回滚两端报告一致 | exit0 | 0 |
| 5 | F-attribution | OB侧balance篡改 baseline DIFFER门禁 | exit3 | 3 |
| 6 | F-attribution | run OB篡改库(单侧报错非致命) | exit0 | 0 |
| 7 | F-attribution | cmp 真实篡改差异归因门禁 | exit3 | 3 |
| 8 | G-stratify | MySQL默认头部采样(漏小账号) | exit0 | 0 |
| 9 | G-stratify | OB默认头部采样(漏小账号) | exit0 | 0 |
| 10 | G-stratify | MySQL分层采样(含小账号) | exit0 | 0 |
| 11 | G-stratify | OB分层采样(含小账号) | exit0 | 0 |
