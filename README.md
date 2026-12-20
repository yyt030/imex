# imex

名称取自 **Im**port + **Ex**port（ImEx）。基于 Go 语言开发的表粒度逻辑导入导出工具，功能设计参考 IBM DB2 的 EXPORT/IMPORT，通过 `--engine` 支持 MySQL（含 MariaDB 与 OceanBase MySQL 模式）、PostgreSQL、达梦 DM8（Oracle 兼容模式）、GaussDB / openGauss 与 Microsoft SQL Server（`mssql`，一期支持 DEL/Parquet 导出、insert/replace 导入与 `list`）。

> **当前版本 `v0.94.0`**（2026-12-20，**Y 档 minor：兑现 327 代码轮——`sqlfuzz run --multi-statement` 多语句文件切分**）。① **背景**：用户问「现在是否可以省掉 gen 步骤，而从日常积累的 sql 中替代？」，确认 run/cmp/rpt 均不硬依赖 gen/manifest 后，按「方向a实现下。多sql的切分是按照行位的分号+换行」实现。② **功能**：新增 `--multi-statement`（默认关、行为不变）；开启时一个 `.sql` 文件按「行尾分号+换行」切为多条语句、每条独立成 case（id=`<文件id>#<n>`、seq=`base*1000+n`，cmp 可跨库配对）；最小状态机感知单/双引号、反引号标识符、行注释、块注释内的分号不切，剥离开头纯注释行、丢弃空语句、文件尾无分号也返回。手工 SQL 目录从此无需 XML/sample/gen 直接 run→cmp→rpt。③ **五面契约（相对 v0.93.0）**：面①帮助面变（run Long+flag、oracle note 68+run 段重取、help_zh 映射、README 选项表）、面②产物字节变（多语句模式新增 case），面③退出码、面④ `IMEX_*`、面⑤服务端语句不变 ⇒ Y 档 `0.93.0 → 0.94.0`。验证：gofmt/`git diff --check`/vet 净、`go test -race ./...` 17 包全绿；`TestSplitSQLStatements` 12 子用例；真机 MySQL8↔OB 4.4.2.1 多语句文件 5 条切分正确、跨库 cmp 5 相同/0 差异、不开开关时整文件当 1 条报 1064（反向印证必要性）、帮助覆盖率与 oracle run 段逐字节 MATCH。**收口真值**：待发版后回填——`release:` 提交 hash＋轻量 tag `v0.94.0`，本地/远端四值逐项相等，按纪律随下一轮带上；上版 v0.93.0 真值 `9ffa3a7`（全 `9ffa3a7cdc2431c610b93c71b66c3dedf6216c3e`）已随本轮回填。完整理由见 `docs/requirements.md` 十四节「变更记录」327–328。
>
> **上版 `v0.93.0`**（2026-12-20，**Y 档 minor：兑现 324–325 两轮——`sqlfuzz` 支持增删改（INSERT/UPDATE/DELETE），并提供 `run --commit` 提交选项**）。① **DML 支持**：`gen`/`run`/`cmp`/`rpt` 全链路打通四种语句——`ClassifySQL` 按首关键字（注释/hint 感知）分流，SELECT/WITH 走 QueryContext 比对结果集，INSERT/UPDATE/DELETE 在事务内执行并按影响行数比对（新增 `DiffKindRowsAffected`），SELECT-era 报告字节兼容（`Kind`/`RowsAffected` 为 omitempty）。② **`--commit`**：`run --commit` 把 DML 事务由默认回滚改为提交、持久化写入；因提交破坏影响行数幂等性，commit 模式 DML 强制单次（warmup=0/repeat=1），SELECT 两种模式均保持调度；默认仍回滚+可重复、两库零污染。③ **五面契约（相对 v0.92.0）**：面①帮助面变（oracle note 66/67 + gen/run 段重取 + help_zh 映射 + README 选项表）、面②产物字节变（run JSONL 加字段、cmp 文本、Excel/Markdown 加影响行数维度），面③退出码、面④ `IMEX_*`、面⑤服务端语句不变 ⇒ Y 档 `0.92.0 → 0.93.0`。验证：gofmt/`git diff --check`/vet 净、`go test -race ./...` 17 包全绿；真机 MySQL8 验证默认回滚零污染（repeat=3 数据不变）、commit 模式 0→1→2 单次提交、影响行数 SAME/DIFF 归因正确、帮助覆盖率与 oracle run 段逐字节 MATCH。**收口真值**：`release:` 提交 `9ffa3a7`（全 `9ffa3a7cdc2431c610b93c71b66c3dedf6216c3e`）＋轻量 tag `v0.93.0`，本地/远端四值逐项相等；上版 v0.92.0 真值 `79bb2b3`（全 `79bb2b3615791d03b8245cb0b6c604dadb685aeb`）已随本轮回填。完整理由见 `docs/requirements.md` 十四节「变更记录」324–325–326。
>
> **上版 `v0.92.0`**（2026-12-19，**Y 档 minor：兑现 322 代码轮——`sqlfuzz`「耗时比」展示精度由 4 位小数改为 2 位（保持倍数语义，非百分比）**）。① **关键澄清**：耗时比是**无量纲倍数**（右耗时÷左耗时，如 1.46 表示右是左的 1.46 倍），**不是百分比**；用户问「是不是百分比？是的话显示为百分比保留两位」，经确认卡选「保持倍数，只改 2 位」——不 ×100、不加 % 号，仅降精度。② **范围（仅展示面，数据层不动）**：perf.csv `f4(st.Ratio)`→`f2`（3.0000→3.00）；`report_render.go` 新增 `round2`，Excel 总览 `RatioAvg` 与明细 `Ratio` 走 `round2` + 新增 `StyleNum2Right`（xlsx numFmtId 165 `0.00`、右对齐、仍是数值）；Markdown `%.4f`→`%.2f`；cmp 终端本就 `%.2f 倍`，不变。③ **数据层零改动**：`PerfStatement.Ratio`/`ReportSummary.RatioAvg`（round4）/`ReportDetail.Ratio`（f4 字符串）/`--latency-ratio` 阈值全部保留原始倍数，降精度只在渲染出口。④ **五面契约（相对 v0.91.0）**：面②产物字节变（perf.csv/Excel/Markdown 的 ratio 精度 4→2 位），面①帮助面零变化（oracle 仅 note 65）、面③退出码、面④ `IMEX_*`、面⑤服务端语句均不变 ⇒ Y 档 `0.91.0 → 0.92.0`。验证：gofmt/`git diff --check`/vet 净、`go test -race ./...` 17 包全绿；`TestRound2`、xlsx 15 号样式断言、perf 断言 3.00；真机 10 XML（529 shapes/0 diff）四展示面一致——perf.csv `1.39`、Excel 总览 `1.46`/明细 `1.39`（numFmt `0.00`、右对齐、数值类型）、Markdown `1.46`/`1.28`/`1.35`、终端 `1.39 倍`，倍数语义未变。**收口真值**：`release:` 提交 `79bb2b3`（全 `79bb2b3615791d03b8245cb0b6c604dadb685aeb`）＋轻量 tag `v0.92.0`，本地/远端四值逐项相等；上版 v0.91.0 真值 `fc726ca`（全 `fc726ca2dadd9a837725d99dd1062cb562300da2`）已随本轮回填。完整理由见 `docs/requirements.md` 十四节「变更记录」322–323。
>
> **上版 `v0.91.0`**（2026-12-19，**Y 档 minor：兑现 320 代码轮——`sqlfuzz report` Excel 数字单元格改为右对齐（会计式对齐）**）。① **数字右对齐**：xlsx 库新增 5 个尾随右对齐样式变体 `StyleCellRight`/`Num3Right`/`GreenRight`/`RedRight`/`TotalRight`（索引 10–14，cellXfs 10→15，既有样式索引不变），`report_render.go` 把总览统计/8 差异归因计数/耗时/耗时比/合计行、明细序号/8 耗时/耗时比全部改走右对齐；绿红填充、千分位 `#,##0.000`、加粗格式保留，文本列（XML/场景/标签/语句ID/备注）、表头、布尔「是/否」与差异归因文字保持原对齐。② **零改动面**：perf.csv／终端无对齐概念、Markdown 数字列本就右对齐，均不变；数据层、退出码、帮助面、阈值不动。③ **五面契约（相对 v0.90.0）**：面②产物字节变（Excel 单元格对齐），面①帮助面零变化（oracle 仅 note 64）、面③退出码、面④ `IMEX_*`、面⑤服务端语句均不变 ⇒ Y 档 `0.90.0 → 0.91.0`。验证：gofmt/`git diff --check`/vet 净、`go test -race ./...` 17 包全绿；`TestRightAlignedStyles` 锁定 5 个 xf 的 horizontal=right 与 numFmt/fill/font 保留；真机 10 XML（529 shapes/0 diff）openpyxl 逐列校验数字列 align=right、文本 align=left、布尔 align=center，构造差异场景确认红色填充数字同样右对齐。**收口真值**：`release:` 提交 `fc726ca`（全 `fc726ca2dadd9a837725d99dd1062cb562300da2`）＋轻量 tag `v0.91.0`，本地/远端四值逐项相等；上版 v0.90.0 真值 `2717ebd`（全 `2717ebdb76b918ab251fa127400addec64a84e78`）已随本轮回填。完整理由见 `docs/requirements.md` 十四节「变更记录」320–321–322。
>
> **上版 `v0.90.0`**（2026-12-19，**Y 档 minor：兑现 315–318 四轮——数据库升级验证三项增强（P0 基线一致性预检／P1 绝对性能阈值／P2 差异归因分类）＋耗时展示 ms 3 位小数与千分位**）。① **P0 基线预检**：新增 `sqlfuzz baseline`（别名 `bl`）连库 stage-0 命令，用与 `compare data` 同一顺序无关摘要核心比对两库同名表全表数据，`--fail-on-diff` 不一致 exit 3，回答"两库起始数据是否一致"；刻意独立成命令以保持 cmp/rpt 纯离线不连库契约。② **P1 绝对阈值**：cmp/rpt 新增 `--min-abs-ms`，"标记偏慢"改为双条件（右/左比值≥`--latency-ratio` 且右侧平均≥阈值），0=关向后兼容，过滤亚毫秒抖动误报。③ **P2 差异归因**：比对核心新增 `DiffKind` 九类归因（missing/one-sided-error/status/row-count/column-count/header/row-order/cell-value/digest），cmp 文本逐条＋汇总展示、rpt Excel 总览加 8 个「差异:*」列与明细「差异归因」列、JSON `--json-dump` 带 `diff_kinds`。④ **耗时展示**：perf.csv／cmp 终端／Excel／Markdown 耗时由 4 位改 3 位小数、≥1000ms 加千分位（`formatMs3`／xlsx `StyleNum3` `#,##0.000`），数据层与 `--min-abs-ms` 阈值仍毫秒原始值。⑤ **五面契约（相对 v0.89.0）**：面①帮助面变（oracle note 62＋四段重取，note 63 仅记录产物字节变更），面②产物字节变（perf.csv 列值／终端／Excel 耗时格式＋归因列），面③新增校验（baseline `--fail-on-diff`、`--min-abs-ms<0`），面④⑤不变 ⇒ Y 档 `0.89.0 → 0.90.0`。验证：gofmt/`git diff --check`/vet 净、`go test -race ./...` 17 包全绿；真机 baseline 一致 exit 0／篡改 exit 3、`--min-abs-ms` 1ms 阈值 2→0 条、归因分类 cmp/rpt/JSON 正确、10 XML 529 same/0 diff、耗时 3 位＋千分位（Excel 保数值类型）。**收口真值**：`release:` 提交 `2717ebd`（全 `2717ebdb76b918ab251fa127400addec64a84e78`）＋轻量 tag `v0.90.0`，本地/远端四值逐项相等；上版 v0.89.0 真值 `4bc94af`（全 `4bc94afa267d39080597ab34312c386eebea7e34`）已随本轮回填。完整理由见 `docs/requirements.md` 十四节「变更记录」315–318–319。
>
> **上版 `v0.89.0`**（2026-12-19，**Y 档 minor：兑现 313 代码轮——`sqlfuzz report`（别名 `rpt`）新增 `--fail-on-diff` CI 门禁，与 cmp 退出码语义完全一致**）。① **report 门禁**：`sqlfuzz rpt --fail-on-diff` 在报表正常写出后，若任一 XML 案例存在至少一处差异（跨所有案例累计）则以退出码 3 结束；不加该选项恒 exit 0。复用 cmp 同款 `common.DifferencesError`（main.go 映射 exit 3）与 flag 描述文本，CI 门禁语义与 cmp 完全一致，help_zh_text 无需新增翻译。实现提取纯函数 `reportExitError(totalDiff, failOnDiff)` 便于单测。② **五面契约（相对 v0.88.0）**：面①帮助面变（report flag 表＋Long 门禁段，oracle note 61＋`## sqlfuzz report` 段重取）、面②产物字节不变（报表内容不改）、面③退出码面新增 exit 3 路径（仅显式 `--fail-on-diff` 且有差异时），面④⑤不变 ⇒ Y 档 `0.88.0 → 0.89.0`。验证：gofmt/`git diff --check`/vet 净、`go test -race ./...` 17 包全绿；真机 1-diff 样例 rpt --fail-on-diff exit 3／无差异 exit 0／有差异不加 flag exit 0，与 cmp 对齐；中英帮助与覆盖率通过、oracle 段逐字 MATCH。**收口真值**：`release:` 提交 `4bc94af`（全 `4bc94afa267d39080597ab34312c386eebea7e34`）＋轻量 tag `v0.89.0`，本地/远端四值逐项相等；上版 v0.88.0 真值 `a055e3b`（全 `a055e3bd3f7c3750791ed762a6bd650ce0f6e0df`）已随本轮回填。完整理由见 `docs/requirements.md` 十四节「变更记录」313–314。
>
> **上版 `v0.88.0`**（2026-12-19，**Y 档 minor：兑现 310–311 两轮——新增 `sqlfuzz report`（别名 `rpt`）离线统一 Excel 报表命令，并把报表数据层合并到 cmp 同一比对核心**）。① **报表命令**：`imex sqlfuzz report`（别名 `rpt`）纯离线文件到文件过滤器，扫描 `--input-dir` 下每个 XML 子目录的 gen/run/cmp 产物，用标准库零依赖 xlsx writer 产出「总览＋逐语句明细＋环境与方法」三页 Excel（＋可选 Markdown/JSON），带表头配色/条件绿红填充/冻结表头/自动筛选；不连库、不重跑 gen/run/cmp，不增大二进制。② **简称**：report 简称 `rpt`（原 `rep` 已废）。③ **数据层合并（方案 B）**：报表不再正则解析 cmp.txt 中文汇总行＋按中文表头读 perf.csv，改为读 left/right.jsonl 后直接复用与 cmp 完全相同的 `CompareReports`+`BuildPerfReport` 核心推导 same/diff/逐语句耗时/偏慢标记，消除脆弱文本耦合、可脱离 cmp 独立工作；`ExitCode` 由 Diff>0→3 真实推导（不再恒 0）；新增 `--latency-ratio`（0=关，与 cmp 同名）控制偏慢标记。④ **五面契约（相对 v0.87.0）**：面①帮助面变（新 report 段＋父命令 stage＋中文映射，oracle note 59/60＋`## sqlfuzz report` 段重取）、面②新增离线产物字节（零差异输入报表逐字节稳定）、面③新增 `--latency-ratio<0` 校验，面④⑤不变 ⇒ Y 档 `0.87.0 → 0.88.0`。验证：gofmt/`git diff --check`/vet 净、`go test -race ./...` 17 包全绿；10 XML 真机全链路（sample→gen→run→cmp→rpt）529 形态/0 差异，v1/v2 报表逐单元格 0 差异、删全部 cmp.txt/perf.csv 后报表仍 0 差异。**收口真值**：`release:` 提交 `a055e3b`（全 `a055e3bd3f7c3750791ed762a6bd650ce0f6e0df`）＋轻量 tag `v0.88.0`，本地/远端四值逐项相等；上版 v0.87.0 真值 `5f87bb3`（全 `5f87bb312512f638f14f420338d6e59c3d69a85b`）已随本轮回填。完整理由见 `docs/requirements.md` 十四节「变更记录」310–312。
>
> **上版 `v0.87.0`**（2026-12-19，**Y 档 minor：兑现 308 代码轮——`sqlfuzz generate` 新增穷举组合模式 `--gen-mode random|exhaustive`，随机模式逐字节零回归**）。① **穷举组合模式**：`--gen-mode random`（默认）按 seed RNG 为每个 `<select id>` 抽 `--iterations-per-id` 个形态，输出与旧版逐字节一致；`--gen-mode exhaustive` 预扫描语句树收集 `<if>`/`<choose>`/`<foreach>`/`ORDER BY` 方向决策点，混合基数枚举全部分支组合，受 `--max-shapes`（默认 10000，`0` 关闭上限）防爆炸保护；值采样（`#{}`/列名/fallback）仍走 RNG，固定 seed 可复现；`<foreach>` 体内嵌套 `<if>` 只绑定一次不随迭代膨胀；动态 `<include refid="${...}">` 在 exhaustive 下报错（候选片段决策点不固定），random 不受影响。② **构建脚本**：Makefile 彻底移除 upx 压缩逻辑（commit `0cccf34`），`make` 永久纯 `go build`、产物由外层 tar.gz/zip 统一压缩。③ **五面契约（相对 v0.86.0）**：面①帮助面变（gen 两 flag＋Long 段＋示例，oracle `## sqlfuzz gen` 重基线 note 58）、面②产物字节变（仅显式 exhaustive 时，默认 random 逐字节不变）、面③新增 usage 校验（非法 gen-mode／负 max-shapes／组合超限），面④⑤不变 ⇒ Y 档 `0.86.0 → 0.87.0`。验证：gofmt/`git diff --check`/vet 净、`go test -race ./...` 16 包全绿；随机模式 24 条固定 seed SQL 哈希与改动前基线逐字节一致（零回归）；离线端到端 exhaustive selectUsers 8 形态（2×2×2）＋selectById 5 形态（foreach 长度）共 13 个符合组合数预期。**收口真值**：`release:` 提交 `5f87bb3`（全 `5f87bb312512f638f14f420338d6e59c3d69a85b`）＋轻量 tag `v0.87.0`，本地/远端四值逐项相等；上版 v0.86.0 真值 `b81a9f1`（全 `b81a9f1ad7c2285d2044dcae1796b4c4a18a9ab0`）已随本轮回填。完整理由见 `docs/requirements.md` 十四节「变更记录」308–309。
>
> **上版 `v0.86.0`**（2026-12-19，**Y 档 minor：兑现 302–306 五轮——性能报告四统计量、分层采样、帮助页按 LANG 中英切换并显式显示 alias、sqlfuzz 子命令全称/简称规范化**）。① **性能报告四统计量**：`sqlfuzz cmp --perf-report` CSV 扩为 14 列中文表头，增平均/最小/中值/最大（avg/min/median/max）毫秒，耗时比仍基于平均值；纯旁路、不改退出码。② **分层采样**：`sqlfuzz sample`/`gen` 新增 `--stratify-by`/`--stratify-groups`，先 `SELECT DISTINCT` 发现分层再逐层取样，适配大小账号数据分布不均；默认头部采样逐字不变。③ **帮助页 i18n**：`--help` 按 `LC_ALL`/`LANG` 仅 `zh_CN` 精确命中时整页中文，其余一律英文；中英文可用命令列表均显式显示 alias 且对齐；运行时输出不受影响。④ **sqlfuzz 全称**：`cmp→compare`（alias `cmp`）、`gen→generate`（alias `gen`）、`run`/`sample` 保持，旧缩写仍解析。⑤ **五面契约（相对 v0.85.0）**：面①帮助面变、面②产物字节变（CSV 14 列/分层产物）、面③新增分层 usage 校验、面⑤分层模式服务端语句变，面④ `IMEX_*` 不变 ⇒ Y 档 `0.85.0 → 0.86.0`。验证：gofmt/`git diff --check`/vet 净、`go test -race ./...` 16 包全绿；英文 oracle 40 MATCH/0 DIFF、真机 MariaDB10.6 分层采样与全流程通过。**收口真值**：`release:` 提交 `b81a9f1`（全 `b81a9f1ad7c2285d2044dcae1796b4c4a18a9ab0`）＋轻量 tag `v0.86.0`，本地/远端四值逐项相等；上版 v0.85.0 真值 `18dd118`（全 `18dd11818154691705a840615d06ec6e041d7ae5`）已随本轮回填。完整理由见 `docs/requirements.md` 十四节「变更记录」302–307。
>
> **上版 `v0.85.0`**（2026-12-18，**Y 档 minor：兑现 299–300 代码轮——`sqlfuzz cmp --perf-report` 性能报告改为 CSV，且终端输出与 CSV 全面中文化**）。① **CSV 性能报告**：`--perf-report <path>` 写纯中文表头 `语句ID,序号,左侧毫秒,右侧毫秒,耗时比,结果相同,标记偏慢,备注`（布尔「是/否」），Excel 可直接导入；纯旁路、不影响退出码。② **报告中文化**：cmp 终端输出「相同/差异/汇总/性能：右侧较慢」全中文；`RenderReport`（run）、帮助面、oracle 段不动。③ **五面契约（相对 v0.84.0）**：面②产物字节变（stdout 与 CSV），面①③④⑤不变 ⇒ Y 档 `0.84.0 → 0.85.0`。验证：gofmt/`git diff --check`/vet 净、`go test -race ./...` 16 包全绿；真机 MariaDB10.6 中文输出（全相同/有差异 exit 3）与纯中文表头 CSV 均正确。**收口真值**：`release:` 提交 `18dd118`（全 `18dd11818154691705a840615d06ec6e041d7ae5`）＋轻量 tag `v0.85.0`，本地/远端四值逐项相等；上版 v0.84.0 真值 `4044513`（全 `40445139e8d39f28f4403d5104c9d842106756bb`）已随本轮回填。完整理由见 `docs/requirements.md` 十四节「变更记录」299–301。
>
> **上版 `v0.84.0`**（2026-12-18，**Y 档 minor：`sqlfuzz cmp` 新增 `--perf-report` 独立结构化 JSON 性能报告**）。兑现变更记录 297 挂账。① **性能比对报告**：`sqlfuzz cmp --perf-report <path>` 把对齐后逐条语句的 `left_ms`/`right_ms`/`ratio`(right÷left)/`result_same`/`flagged_slower` 写成结构化 JSON 到独立文件，默认关闭、由 flag 控制；阈值取 `--latency-ratio`（0 时比值照报、不标记）；与 `--output`/`--messages` 同路径 usage exit 2。**纯旁路**——性能报告不进 same/diff、不影响 `--fail-on-diff` 退出码， Never fails on perf。② **五面契约（相对 v0.83.1）**：面①帮助面变（cmp 新 flag+示例行、oracle `## sqlfuzz cmp` 段重取）；面②③④⑤不变（不给 flag 零产物、退出码语义、`IMEX_*`、服务端语句均未变）⇒ Y 档 `0.83.1 → 0.84.0`。验证：gofmt/`git diff --check`/vet 净、`go test -race ./...` 16 包全绿；真机 MariaDB10.6 sample→gen→run×2→cmp `--latency-ratio 1.2 --perf-report` 产出真实毫秒/比值、flagged=0、exit 0。**收口真值**：`release:` 提交 `4044513`（全 `40445139e8d39f28f4403d5104c9d842106756bb`）＋轻量 tag `v0.84.0`，本地/远端四值逐项相等；上版 v0.83.1 真值 `a3c62b7`（全 `a3c62b741c397d2262642a90e2aee06e3ceb77c4`）于本轮回填。完整理由见 `docs/requirements.md` 十四节「变更记录」297–298。
> **上版 `v0.83.1`**（2026-12-18，**Z 档 patch：纯文档收口——无功能／代码变化，唯一内容是把上一轮按纪律「随下一轮带上」的 v0.83.0 收口真值回填落盘并补齐三处记账**）。五面契约相对 v0.83.0 全不变：`cmd/` 零改动、帮助面零变、产物字节／退出码／`IMEX_*` 环境变量／服务端语句均不变。验证：gofmt／`git diff --check`／vet 净、`go test -race ./...` 16 包全绿（无代码改动，复跑确认）。**收口真值（v0.84.0 轮回填）**：`release:` 提交 `a3c62b7`（全 `a3c62b741c397d2262642a90e2aee06e3ceb77c4`）＋轻量 tag `v0.83.1`，本地/远端四值逐项相等；上版 v0.83.0 真值 `0d6f1cf`（全 `0d6f1cffa4fce1fc310f00841cb9272c61a5f77e`）已随 v0.83.1 轮回填。完整理由见 `docs/requirements.md` 十四节「变更记录」296。
> **上版 `v0.83.0`**（2026-12-18，**Y 档 minor：一次性收口 286–294 九轮——新增 `compare variables` 连库变量比对、`compare`/`show`/`list` 三族规范名/简称对调并统一 3–4 字母简称、`list routines` 拆 `procedures`/`functions`、全子命令真机端到端覆盖**）。兑现变更记录 286–294 挂账。① **新命令**：`compare variables`（简称 `vars`）连两个库实时读取全部系统变量、逐字对比（不做忽略/归一化），`--show-same`/`--fail-on-diff`（差异退出 3），实例级、不需表/库；四引擎分别走 `SHOW GLOBAL VARIABLES`/`pg_settings`/`v$parameter`/`sys.configurations`。② **三族命名统一**：`compare`/`show`/`list` 一律「全名做规范名、短名做简称」，父命令帮助只列全名、短名仍可输入；简称统一 3–4 字母——`schema→sche`、`procedure→proc`、`function→func`，`data`/`view` 按要求**无简称**；`list routines`（连同 `--type`）拆分退役为 `procedures`/`functions`（简称 `proc`/`func`），新旧查询路径在五引擎上 SQL 逐字节一致（catalog 内部 `--type` 路径不变）；`compare table` 的 `obj`/`object` 兼容别名删除。③ **端到端**：新增 `all_subcommands_e2e_test.go`，把 39 个叶子命令里此前缺覆盖的 12 个（version/encrypt/exec/profile/catalog snapshot/compare catalog/profile/variables/sqlfuzz gen/run/cmp/sample）全部补齐真机自动化路径。④ **五面契约（相对 v0.82.0）**：面①帮助面变（三族帮助面/别名行、新增 variables 与两个拆分命令、退役别名与旧简称）、面③退出码面变（新 usage/exit 3 路径、退役别名与旧简称落 usage exit 2）；面②产物字节、面④ `IMEX_*`、面⑤服务端语句不变（引擎校验 key 与 SQL 构建代码零改动）⇒ Y 档 minor `0.82.0 → 0.83.0`。验证：gofmt/`git diff --check`/vet 净、`go test -race ./...` 16 包全绿；oracle 重基线 28 段+新增 2 段（MATCH 20→40、段 42→44、历史 DIFF 21→3）；真机 MariaDB10.6 全子命令 e2e 7 测试 PASS、三族新简称解析与旧简称退役、五引擎查询路径 parity。**收口真值（v0.83.1 轮回填）**：`release:` 提交 `0d6f1cf`（全 `0d6f1cffa4fce1fc310f00841cb9272c61a5f77e`）＋轻量 tag `v0.83.0`，本地/远端四值逐项相等；上版 v0.82.0 真值 `b7163fd`（全 `b7163fd5797b26414c9e1404a634881ed50f3a49`）已随 v0.83.0 轮回填。完整理由见 `docs/requirements.md` 十四节「变更记录」286–295。
> **上版 `v0.82.0`**（2026-12-18，**Y 档 minor：新增 `sqlfuzz sample`（别名 `samp`）子命令——只连库采样、产出与 `gen --sample-file` 字节兼容的 JSON 快照，不生成任何 SQL**）。兑现变更记录 284 挂账。① **新命令**：连库对指定表跑 `SELECT * FROM <t> LIMIT n`，写快照 JSON（值池 Columns／列名 ColumnNames／类型族 TypeFamily）；表来源为显式 `--sample-table`（优先）或从可选 `--xml` 的 FROM/JOIN/UPDATE/INTO 推断（复用 `ExtractSampleTables`），二者皆无则 usage exit 2；输出走 `resultSink`（`--output/-o` 可选、缺省 stdout、`--no-overwrite` 拒覆盖、`--messages` 只收日志）。② **复用与零回归**：把 gen 的「连库+ping 重试+采样」抽成公共 `sampleFromDB`，gen 在线分支改调它、行为逐字不变（`source=database`、错误文案保持）；`SaveSampler`/`LoadSampler` 抽出 `SamplerJSON`/`LoadSamplerBytes` 保证两种输出同构；新增 `config.SqlfuzzSampleConfig`；父命令帮助纳入 sample。③ **五面契约（相对 v0.81.0）**：面①帮助面变（新增 `sqlfuzz sample --help`、`sqlfuzz --help` 命令列表与 Long）、面③退出码面变（新增 sample usage exit 2 路径）；面②产物字节、面④ `IMEX_*`、面⑤服务端语句不变 ⇒ Y 档 minor `0.81.0 → 0.82.0`。验证：gofmt/`git diff --check`/vet 净、`go build` 成、`go test -race ./...` 16 包全绿；oracle 重基线 `## sqlfuzz` 段＋新增 `## sqlfuzz sample` 段（20 MATCH/21 历史遗留 DIFF）；真机 MariaDB10.6 采样产物含真实 DECIMAL/DATE 类型族、`--xml` 推断出 `tables=[users]`、stdout/`--no-overwrite` 正确，离线 `gen --sample-file` 零 DB flag 直接消费快照出 SQL、gen 在线两次同 seed 逐字节一致（零回归）。**收口真值（v0.83.0 轮回填）**：`release:` 提交 `b7163fd`（全 `b7163fd5797b26414c9e1404a634881ed50f3a49`）＋轻量 tag `v0.82.0`，本地/远端四值逐项相等；上版 v0.81.0 真值 `b5be14a`（全 `b5be14a2416da5c667e780829ebeefb140166b04`）已随 v0.82.0 轮回填。完整理由见 `docs/requirements.md` 十四节「变更记录」284–285。
> **上版 `v0.81.0`**（2026-12-18，**Y 档 minor：全库死代码清理——删除 v0.79.0 遗留的 sqlfuzz internal 单体层、被取代的死函数，以及失效 CLI flag `--shard-buffer-mb` 整套**）。兑现变更记录 282 挂账。① **A 类纯内部死代码（6 处，零行为变化）**：删除 `internal/sqlfuzz/fuzz.go` 整文件——`RunSQL` 零调用、`CompareOrdered` 零生产调用（仅被自身测试引用），二者是 v0.79.0 删除裸 sqlfuzz 单体命令时漏删的 internal 残留（`run` 命令走 `repeated.go` 独立执行、`compare_reports.go` 有独立比对实现）；`fuzz_test.go` 删 5 个 `TestCompareOrdered*`，保留测活代码的 `TestNormalizeCellTemporal`/`TestRenderReport`；删死类型 `GeneratedFile`（`GenerateFiles` 实返 `[]ManifestEntry`）、被 `CompressedExts` 取代的 `CompressionExt`、被 `truncateSQLTo` 取代的 `truncateSQL`。**保留**：`Result`/`RowDiff` 类型仍被 `render.go`/`compare_reports.go` 使用，`cleanErr` 仍被 `repeated.go` 使用。② **B 类死 CLI flag**：删除 `--shard-buffer-mb` 整套（flag 注册、`ShardBufferMB` 字段、`DefaultShardBufferMB` 常量、`validateShardBufferMB`、configlog 打印项、2 个边界/fuzz 测试、README 参数表活文档条目）。该 flag 描述自承 "Reserved; unused"，v0.72.0 并行导出改每分片独立临时文件后 Look-ahead 预算即取消、无任何业务逻辑读取；帮助快照 oracle 本就不含该 flag，故删除未新增 DIFF、无需重基线。③ **五面契约（相对 v0.80.0）**：面①帮助面变（export help 去 `--shard-buffer-mb` 一行）、面③退出码面变（传该 flag 由范围校验 usage exit 2 变 Cobra unknown flag）；面②产物字节、面④ `IMEX_*`、面⑤服务端语句不变 ⇒ Y 档 minor `0.80.0 → 0.81.0`。验证：gofmt/`git diff --check`/vet 净、`go build` 成、`go test -race ./...` 16 包全绿；帮助快照 19 MATCH/21 历史遗留 DIFF 不变（本次零新增 DIFF）；12 文件 +1/−268 行。**收口真值（v0.82.0 轮回填）**：`release:` 提交 `b5be14a`（全 `b5be14a2416da5c667e780829ebeefb140166b04`）＋轻量 tag `v0.81.0`，本地/远端四值逐项相等；上版 v0.80.0 真值 `c059ab2`（全 `c059ab26bb99e50487c46c31e3154df7f922884e`）随本轮回填。完整理由见 `docs/requirements.md` 十四节「变更记录」282–283。
> **上版 `v0.80.0`**（2026-12-18，**Y 档 minor：sqlfuzz gen 的 --sample-table 改为可选、缺省时从 mapper 的 FROM/JOIN 自动推断采样表（显式优先）**）。兑现变更记录 280 挂账。① **sample-table 自动推断**：新增 `internal/sqlfuzz/tables.go` 的 `ExtractSampleTables`，扫描 `<select>` 正文与 `<sql>` 片段的 text 节点，从 `FROM/JOIN/UPDATE/INTO` 提取表名（schema 限定取末段、反引号/双引号/方括号 unquote、剥 `--`/`/* */` 注释、跳过子查询与 DUAL；动态表名 `FROM ${t}` 自然跳过）。`validateSqlfuzzGenConfig` 移除必填检查，推断移到 `ParseMapper` 之后：未显式给且非离线时推断、推断不出则 usage exit 2 提示补 `--sample-table`/`--sample-file`；**显式 `--sample-table` 优先**，`--sample-file` 离线路径不受影响。② **五面契约（相对 v0.79.0）**：面①帮助面变（gen 的 --sample-table 由必填变可选、Long/示例/flag 说明/oracle `## sqlfuzz gen` 段）；面②③④⑤不变（产物字节、`IMEX_*`、退出码语义、服务端语句均未变，仅默认采样表来源由用户显式转为从 XML 推断）⇒ Y 档 minor `0.79.0 → 0.80.0`。验证：gofmt/`git diff --check`/vet 净、`go test -race ./...` 16 包全绿、帮助快照 19 段 MATCH（gen 段重基线）；真机 MariaDB10.6：不传表名日志 `inferred sample tables=[fuzz_demo]`、产物与显式传表逐字节一致（同 seed/SHA-256）、显式值优先、动态表名 usage 报错、离线 `source=sample-file` 不触发推断。**收口真值（v0.81.0 轮回填）**：`release:` 提交 `c059ab2`（全 `c059ab26bb99e50487c46c31e3154df7f922884e`）＋轻量 tag `v0.80.0`，本地/远端四值逐项相等；上版 v0.79.0 真值 `811a1ee`（全 `811a1ee1fc340d73e3fcc11717fda95ff1f6ec75`）随本轮回填（v0.80.0 轮已回填）。完整理由见 `docs/requirements.md` 十四节「变更记录」280–281。
> **上版 `v0.79.0`**（2026-12-18，**Y 档 minor：落实 CLI 评审 F1/F2——sqlfuzz 裸命令退化为纯父命令、收敛离线日志 flag**）。兑现变更记录 278 挂账（评审报告 `/workspace/imex-cli-review-2026-12-17.html`）。① **F1 sqlfuzz 裸命令退化为纯父命令**：此前裸 `imex sqlfuzz` 保留一份完整单体实现（`runSqlfuzz` 约 145 行，自带解析→采样→生成→双库执行→比对→出报告全流程），与 `gen/run/cmp` 三段管道构成两套并行路径；本轮删除单体 `RunE` 与全部死代码（含 `config.SqlfuzzConfig`），裸命令改为纯 usage 父命令——不带子命令时只报用法提示（exit 2）、不连任何数据库，与 compare/list/show 同形。三段管道 `gen|run|cmp` 是唯一支持形态，产物仍为纯文本文件集、可审查可复现。② **F2 收敛离线日志 flag**：新增 `registerOfflineLogFlags(f, noun)`，`compare catalog`/`compare profile`/`sqlfuzz cmp` 复用 `--messages`/`--log-format`（此前三处逐字重复）；三处帮助逐字节零变化。③ **五面契约（相对 v0.78.0）**：面①帮助面变（裸 sqlfuzz 段 29 flag→1 flag、Long 文案重写）、面③退出码面变（裸 sqlfuzz 由缺 --engine 报错变 usage exit 2）；面②导出/导入产物字节、面④ `IMEX_*`、面⑤服务端语句不变（三段管道零改动）⇒ Y 档 minor `0.78.0 → 0.79.0`。验证：gofmt/`git diff --check`/vet 净、`go test -race ./...` 16 包全绿、`go build` 成；oracle 全量 19 段 MATCH、21 段历史遗留漂移零改动；裸 sqlfuzz 与 compare/list/show 退出码同形、零连库；改动 8 文件 +48/−452 行（净删重复代码）。**收口真值（v0.80.0 轮回填）**：`release:` 提交 `811a1ee`（全 `811a1ee1fc340d73e3fcc11717fda95ff1f6ec75`）＋轻量 tag `v0.79.0`，本地/远端四值逐项相等；上版 v0.78.0 真值 `6d6d531`（全 `6d6d531ae10d6dfb9f18c0610422bec9abc286ce`）随本轮回填（v0.79.0 轮已回填）。完整理由见 `docs/requirements.md` 十四节「变更记录」278–279。
> **上版 `v0.78.0`**（2026-12-17，**Y 档 minor：compare 命令族扩充至 table + 六定义子命令，新增 catalog/profile 两场景命令，修 export probe LIMIT 方言并全量真机全绿**）。兑现变更记录 274/275/276 三批挂账。① **compare 命令族**：`object` 正名为 `table`（别名 `tab`/`obj`/`object`，旧名保留兼容）；新增 `compare sch`/`vws`/`trg`/`evt`/`prc`/`fcn` 六个定义子命令，复用 `show.Run` 原样读 `SHOW CREATE` 定义文本，逐行归一化（trim／折叠空白／去行尾分号／丢整行注释与空行／小写）后按行号对齐比对，与 show 同源（3 条一致性真机用例钉住）。② **场景 1 版本升级**：新增 `catalog snapshot` 采集离线对象快照（复用 `list.BuildQuery` 枚举 + `show.Run` 读定义，忽略易变属性），`compare catalog left.json right.json` 按 (schema,kind,name) 对齐分类 Added/Removed/DefChanged/AttrsChanged/Same。③ **场景 2 数据迁移**：新增 `profile` 全表画像（count/nulls/distinct/min/max/max_len + U+FFFD/NUL/非法 UTF-8 哨兵），`compare profile` 字段级 changed/added/removed。二者均为纯文件比对、不连库。④ **sqlfuzz 真实列类型**：`familyList()` 优先用 `DatabaseTypeName()` 细化类型族（修 `timestamp(6) with time zone` 截断），`asLiteral`/`fallbackLiteral` 按细族造值——真机 DECIMAL→`5.87`、YEAR→`2002`、DATE→`'2021-02-14'`，离线/在线逐字节一致。⑤ **export probe 方言修复**：`BuildProbeQuery()` 非 MySQL 引擎不再输出 MySQL `limit off, 1`，改标准 `LIMIT 1 OFFSET n`（MySQL 路径字节不变）。⑥ **五面契约（相对 v0.77.0）**：面①帮助面变（table 正名 + 六定义子命令 + catalog/profile 四新命令 + root 描述 + oracle 多段）、面③退出码面变（definition/catalog/profile 比对新增 `--fail-on-diff` exit 3、离线子命令参数错误 exit 2）、面⑤服务端语句变（非 MySQL probe LIMIT 方言）；面②导出/导入产物字节不变（MySQL 路径不变、新产物为独立 JSONL）、面④ `IMEX_*` 不变 ⇒ Y 档 minor `0.77.0 → 0.78.0`。验证：gofmt/`git diff --check`/vet 净、`go test -race ./...` 16 包全绿、`go build` 成；oracle 本轮改动的 15 段与二进制逐字节 MATCH；三引擎真机 114/114 PASS、281 断言、0 FAIL/SKIP/RACE；show/compare 一致性三用例全 PASS。**收口真值（v0.79.0 轮回填）**：`release:` 提交 `6d6d531`（全 `6d6d531ae10d6dfb9f18c0610422bec9abc286ce`）＋轻量 tag `v0.78.0`，本地/远端四值逐项相等；上版 v0.77.0 真值 `6ac99fb`（全 `6ac99fb4ef247ca51cb5faf7ad2707a41349fa5d`）随本轮回填（v0.78.0 轮已回填）。完整理由见 `docs/requirements.md` 十四节「变更记录」274–277。
> **上版 `v0.77.0`**（2026-12-17，**Y 档 minor：`compare` 拆成 object/data 子命令族 + 裸命令改纯父命令，并修复 sqlfuzz 两缺陷**）。兑现变更记录 271/272 两轮挂账。① **compare 命令族**：裸 `compare`（含 `cmp`）由叶命令变**纯父命令**——裸调用不连库、只报用法提示（exit 2）；比较能力全在 `compare object`（别名 `obj`，仅结构）与 `compare data`（仅全表数据摘要、独立 `MATCH`/`DIFFER`）两个子命令里；旧的 `--data` 开关与 `config.CompareConfig.Data` 字段整体移除，删除死代码 `runCompare`，父命令零比对 flag，flag 按 scope 精确收窄（越界报 unknown flag）。② **sqlfuzz 两缺陷修复**：动态 refid `<include refid="${...}">` 按 seed 从 `<sql id>` 池稳定选片段展开；跨库名「同错」经 `normaliseError()` 归一库名限定符后不再误判 DIFF。③ **五面契约（相对 v0.76.1）**：面①帮助面变（compare 叶→父 + 两子命令 + root 描述 + oracle 三段）、面③退出码面变（裸 compare 变 usage exit 2、`--data` 移除、data 独立 fail-on-diff）；产物字节、`IMEX_*`、服务端语句不变 ⇒ Y 档 minor `0.76.1 → 0.77.0`。验证：gofmt/`git diff --check`/vet 净、`go test -race ./...` 全绿、`go build` 成；oracle 三段逐字节 MATCH、命令树 8 路径与端到端退出码全验证、sqlfuzz 10 mapper 两缺陷回归通过。**收口真值（v0.78.0 轮回填）**：`release:` 提交 `6ac99fb`（全 `6ac99fb4ef247ca51cb5faf7ad2707a41349fa5d`）＋轻量 tag `v0.77.0`，本地/远端四值逐项相等；上版 v0.76.1 真值 `94cce77`（全 `94cce77e80d91a8fe22bb4be403966438f5d60c9`）随本轮回填（v0.77.0 轮已回填）。完整理由见 `docs/requirements.md` 十四节「变更记录」271–273。
> **上版 `v0.76.1`**（2026-12-17，**Z 档 patch：修复 `sqlfuzz gen` 的 `${dir}` 类方向占位符被误当列名**）。兑现变更记录 270 挂账——测试中发现的真实缺陷：`substitutionValue()` 原只把名字含 `asc`/`desc` 的 `${}` 占位符识别为排序方向，其余一律替换为随机列名，导致 `ORDER BY id ${dir}` 生成 `ORDER BY id name/id` 语法错误。① **修复**：`internal/sqlfuzz/generate.go` 引入归一化（去 jdbcType 逗号后缀与点号限定前缀）+ 方向词表（`dir`/`direction`/`sort`/`order`/`sortDir`/`orderDir`/`asc`/`desc` 等）与列语义词表（`orderBy`/`orderCol`/`col`/`column`/`field`）——**列语义优先**（`${orderBy}` 仍是列名，不破坏既有测试），未识别名字回退列名作安全默认，保留 asc/desc 后缀历史兼容。② **验证**：新增 3 组回归测试（方向词表/列语义保持/端到端 `${dir}`）；全量 QA 全绿（gofmt/vet/`go test -race` 14 包/build）；MariaDB 10.6 端到端——修复前 12 条中 6 条语法错误，修复后 12 条全 `status:ok`、生成的 ORDER BY 全为 `ASC/DESC`，固定 seed 三方字节可复现，cmp 12 same exit 0。③ **五面契约（相对 v0.76.0）**：帮助面、退出码、`IMEX_*`、服务端语句、导出/导入产物字节全不变（sqlfuzz 输出无字节一致性契约）⇒ Z 档 patch `0.76.0 → 0.76.1`。**收口真值（v0.77.0 轮回填）**：`release:` 提交 `94cce77`（全 `94cce77e80d91a8fe22bb4be403966438f5d60c9`）＋轻量 tag `v0.76.1`，本地/远端四值逐项相等；上版 v0.76.0 真值 `846381b`（全 `846381b8f6fc6bf601bc3b20cf090c50de672d2f`）随本轮回填。完整理由见 `docs/requirements.md` 十四节「变更记录」270。
> **上版 `v0.76.0`**（2026-12-17，**Y 档 minor：`sqlfuzz` 按 Unix 编程艺术改造为三段可组合管道 `gen|run|cmp`**）。兑现变更记录 267（新增单体 `sqlfuzz`）与 268（三段管道化改造）两轮挂账。① **命令族**：`sqlfuzz` 由叶命令变父命令，`gen`/`run`/`cmp` 三段独立、以纯文本文件衔接——`gen` 解析单个 MyBatis XML、采样、按 seed 随机展开生成 `<id>.<seq>.sql` 文件集 + `manifest.jsonl`（固定 seed 整目录字节可复现，`--dedup` 去重，`--dump-sample`/`--sample-file` 离线快照）；`run` 只连一个库、每条 SQL `--warmup` + `--repeat` 统计 avg/min/max/p95 毫秒、产出 JSONL 报告（`--digest-only`/`--fail-fast`）；`cmp` 读两份报告按 `(id,seq)`/SHA 对齐、逐行有序比对、`--show-same`/`--latency-ratio`/`--fail-on-diff`（差异 exit 3）。无子命令的旧 `sqlfuzz` 保留并打 WARN 迁移提示。② **工件全为纯文本**（SQL/manifest.jsonl/report.jsonl），可用 head/grep/wc/jq 直接审查；新增 `internal/sqlfuzz` 的 artifact/repeated/compare_reports/generate_files 模块，`internal/config` 拆 Gen/Run/Cmp 三份配置。③ **五面契约（相对 v0.75.0）**：面①帮助面变（sqlfuzz 叶→父 + 三子命令 + root 两处命令描述）、面③退出码面变（cmp 新增 exit 3 路径）；产物字节、`IMEX_*`、服务端语句全不变 ⇒ Y 档 minor `0.75.0 → 0.76.0`。验证：gofmt/`git diff --check`/`go vet ./...` 净、`go test -race ./...` 14 包全绿、`go build` 成；oracle `sqlfuzz`/`gen`/`run`/`cmp` 四段与二进制 `--help` 逐字节 MATCH；MariaDB 10.6 双库端到端——固定 seed 在线/离线/重跑三方 SQL 逐字节相同，gen 10 条→双库 run→cmp 相同数据 10 SAME exit 0，改右库一行精确报 `row=2 col=2 (name) left=alice right=CHANGED` 且 `--fail-on-diff` exit 3，digest-only 与 latency-ratio 均通过。**收口真值**：待发版后回填——`release:` 提交 hash＋轻量 tag `v0.76.0`，本地/远端四值逐项相等，按纪律随下一轮带上；上版 v0.75.0 真值 `a9c8bb5`（全 `a9c8bb50bad7e4630f02743f1851a3aaf91b9110`）随本轮回填。完整理由见 `docs/requirements.md` 十四节「变更记录」267–268。 **收口真值（v0.76.1 轮回填）**：`release:` 提交 `846381b`（全 `846381b8f6fc6bf601bc3b20cf090c50de672d2f`）＋轻量 tag `v0.76.0`，本地/远端四值逐项相等。
> **上版 `v0.75.0`**（2026-12-17，**Y 档 minor：回退单线程导出 `--batch-size` 默认值 100→1000**）。兑现变更记录 265 回退轮：用户裁定「算了还是回退这个需求，还保持 1000」，撤销 263/264 两轮的默认值下调。因 v0.74.0 已经 tag＋push＋打包，按纪律「已发布历史不可改写」不改写旧 tag/commit，而是新开一笔回退提交、帮助面从 `default 100` 修回 `default 1000` 并新发 v0.75.0。① **代码**：4 个纯代码文件（`config.go`、`export_flags.go`、`exporter.go`、`cli_matrix_test.go`）精确还原到 v0.73.0 状态——删除 `DefaultExportBatchSize=100`、恢复共用 `DefaultBatchSize=1000`、export 侧 5 处引用回指它、import 侧零改动、at-default 用例 100 回改 1000。② **文档**：README export 参数表默认值 100→1000、`cli-oracle.txt` export help 行 `(default 100)`→`(default 1000)` 并追加 note 48；v0.74.0 的 append-only 记账（README 上版横幅、CONTEXT 八十四节、requirements 263/264、oracle note 47）全部保留不删。③ **五面契约（相对 v0.74.0）**：仅面①帮助面变（export batch-size 默认值一行 100→1000，且相对 v0.73.0 逐字节一致）；产物字节、退出码、`IMEX_*`、服务端语句全不变 ⇒ Y 档 minor `0.74.0 → 0.75.0`。验证：gofmt/`git diff --check`/`go vet ./...` 净、`go test -race ./...` 13 包全绿、`go build` 成；export help diff vs v0.74.0 仅 1 行、vs v0.73.0 逐字节一致；import help 不变；产物字节与 v0.73.0 一致。**收口真值**：待发版后回填——`release:` 提交 hash＋轻量 tag `v0.75.0`，本地/远端四值逐项相等，按纪律随下一轮带上；上版 v0.74.0 真值 `ae42586`（全 `ae425866687293d42713a01c9269238da044b59e`）随本轮回填。完整理由见 `docs/requirements.md` 十四节「变更记录」265–266。 **收口真值（v0.76 轮回填）**：`release:` 提交 `a9c8bb5`（全 `a9c8bb50bad7e4630f02743f1851a3aaf91b9110`）＋轻量 tag `v0.75.0`，本地/远端四值逐项相等。
> **上版 `v0.74.0`**（2026-12-16，**Y 档 minor：单线程导出 `--batch-size` 默认值 1000→100**）。兑现变更记录 263 代码轮。承接基准评估（`/workspace/imex_export_batch_size_bench_2026-12-16.md`）：v0.73.0 + MariaDB 10.6 `bench_lay` 209 万行 DEL 192MB、单线程 6 轮交错中位数——batch=1 为 1.99s/34.6MB、100 为 1.58s/34.3MB（1.26×）、1000 为 1.60s/34.9MB、10000 为 1.60s/47.0MB；100/1000/10000 落在同一噪声带、10000 白抬 35% 内存，故取甜点 100（另单独复测 10000 十轮无离群，确认首轮 2.87s 系环境噪声）。① **常量隔离**：`config.go` 拆分出 `DefaultExportBatchSize=100` 专供 export，`DefaultBatchSize=1000` 保留给 import（决定 INSERT 批大小、进产物语义，不得联动）；改动前核对全部引用点（export 5 处、import 2 处），export 全改指新常量、import 零改。② **改点**：`export_flags.go`、`NewExportConfig`、`exporter.go` 兜底与 `pipelineOptionsIgnoredByParallel`、`cli_matrix_test.go` at-default 用例、README export 参数表、`cli-oracle.txt`（help 行 + note 47）。③ **五面契约（相对 v0.73.0）**：仅面①帮助面变（export batch-size 默认值一行，import help 逐字节不变）；产物字节、退出码、`IMEX_*`、服务端语句全不变 ⇒ Y 档 minor `0.73.0 → 0.74.0`。验证：gofmt 0、`git diff --check` 0、`go vet ./...` 净、`go test -race ./...` 13 包全绿、`go build` 成；export help diff vs v0.73.0 二进制仅 1 行、import help 0 行；真实库新默认(100)与旧默认(1000)产物 md5 同为 `1bab85023b37a7509001226aa10563f6`、逐字节一致。**收口真值**：待发版后回填——`release:` 提交 hash＋轻量 tag `v0.74.0`，本地/远端四值逐项相等，按纪律随下一轮带上；上版 v0.73.0 真值 `e363739`（全 `e36373901365d08bea107f99a68cf90f2a15e0cc`）随本轮回填。 **收口真值（v0.75 轮回填）**：`release:` 提交 `ae42586`（全 `ae425866687293d42713a01c9269238da044b59e`）＋轻量 tag `v0.74.0`，本地/远端四值逐项相等。完整理由见 `docs/requirements.md` 十四节「变更记录」263–264。
> **上版 `v0.73.0`**（2026-12-15，**Y 档 minor：修复 snappy 并行导出字节一致性 bug**）。兑现 260–261 两轮：260 轮拿 v0.72.0 二进制在本地 MariaDB 10.6（200 万行、192 MB DEL）实测单/多线程导出——none/snappy/SQL 在 t4 约 1.3×、t8 无进一步提升、**zstd 无加速**（压缩 CPU 串行成瓶颈），同时发现 **snappy 下 `--threads 1` 产物与 t2/4/8 字节不一致**（47,686,088 B vs 47,689,514 B），违反 258/259「三种压缩逐字节一致」契约；261 轮定位并修复。① **根因**：s2 `WriterSnappyCompat()+WriterBetterCompression()` 的压缩块边界取决于 Write 调用模式——单线程 `exportSingle` 用一个 256KiB bufio 连续喂 header＋数据行，而 `mergeShardsToSum` 把 header 经 `writer.Flush()` 单独写一个小块、分片按 256KiB 写又触发 header 提前 flush，两条路径 Write 模式不同 ⇒ 块错位、字节不同（解压明文相同、数据无误；zstd 内部吞差异故不暴露）。② **修复**：header 先渲染到 `bytes.Buffer` 再作为普通字节连续写进 256KiB shared bufio，分片以 4KiB 小块喂入（不触发 header 提前 flush），SQL footer 同法渲染追加，最后 `shared.Flush()` 一次排空。③ **测试**：参考流 `serialCompressedDump` 同步复刻真实单线程路径（不再复刻 bug 路径），新增 `TestMergeShardsSnappyLargeIsByteIdentical`（60,000 行跨多个 snappy 块）并反向验证能抓 bug。④ **复测**：真实库 snappy t1/t2/t4/t8 md5 全等 `a0815aa666db…`，DEL/SQL×none/zstd/snappy 六种组合各线程全一致（SQL extended-insert 仍 2 种 md5，属历史已知边界非 bug）。**五面契约（相对 v0.72.0）**：产物字节变（snappy 并行产物从 bug 态修回与 `--threads 1` 一致，面②），帮助面、退出码、`IMEX_*`、服务端语句全不变 ⇒ Y 档 minor `0.72.0 → 0.73.0`。验证：gofmt 0、`git diff --check` 0、`go vet ./...` 净、`go test -race ./...` 13 包全绿、`go build` 成；export help 相对 v0.72.0 二进制逐行 diff **0 行**。**收口真值**：待发版后回填——`release:` 提交 hash＋轻量 tag `v0.73.0`，本地/远端四值逐项相等，按纪律随下一轮带上；上版 v0.72.0 真值 `251b023`（全 `251b02375cdce319d1920433a517f71b65df9540`）随本轮回填。 **收口真值（v0.74 轮回填）**：`release:` 提交 `e363739`（全 `e36373901365d08bea107f99a68cf90f2a15e0cc`）＋轻量 tag `v0.73.0`，本地/远端四值逐项相等。完整理由见 `docs/requirements.md` 十四节「变更记录」260–262。
> **上版 `v0.72.0`**（2026-12-14，**Y 档 minor：并行导出的稳定性与可观测性重构**）。承接「并行导出可观测性与可靠性」连续七个代码轮（变更记录 252–258），本轮统一发版兑现。① **SQL 文本精简化**（252）：分片与探测 SQL 去掉冗余表名前缀——单表无别名时走裸列名、有别名时保留、多表 JOIN 回落原限定符（`columnQualifier`），缩短打印日志中的 SQL 文本。② **worker/shard 关联日志**（253）：`shard export begin/completed` 与写入侧日志补 `worker`/`shard` 字段，失败信息以 `(worker N, SQL: ...)` 开头，并行时可直接定位到具体 worker。③ **分片文件方案**（254–258）：撤销早期「单一 writer + 有界队列」流式方案，改为每分片写独立临时文件、消除队头背压（避免慢盘/大分片填满队列导致 `rows.Next()` 停摆、socket 空闲误报 `no row arrived for this long` 及 LB/NAT 掐断报 `invalid connection`）；分片名 `<output>.<pid>.<unix秒>.<段号>`（255）让并发指向同一目标的导出互不覆盖。④ **合并流程定稿**（256–258）：历经「首分片让位」「每片独立压缩帧再拼接」两版后回退到**单文件级压缩帧按段号顺序合并**——列头＋各分片＋footer 全部流经同一个压缩帧，写进 `<output>.<pid>.<unix秒>.sum` 暂存后 `os.Rename` 原子提交。⑤ **字节一致性**：最终方案下 `none`/`zstd`/`snappy` 三种压缩的并行产物与 `--threads 1` **逐字节一致**（实测探针证明 snappy 对 Write 分块敏感，故合并拷贝固定 256KiB 显式 `Read/Write`、刻意不用 `io.Copy`，与串行 bufio 对齐）；`--shard-buffer-mb` 保留兼容但标记 reserved、不再生效。**五面契约（相对 v0.71.0）**：面①帮助面变（`--shard-buffer-mb` 描述改 reserved）、面②日志内容变（worker/shard 与合并阶段新记录，走 stderr 非产物文件）、面⑤服务端语句变（分片/探测 SQL 去冗余表名前缀）；面③退出码、面④ `IMEX_*` 不变 ⇒ Y 档 minor `0.71.0 → 0.72.0`。验证：gofmt 0、`git diff --check` 0、`go vet ./...` 净、`go test -race ./...` 13 包全绿、`go build` 成；export help 相对 v0.71.0 二进制逐行 diff 仅 `--shard-buffer-mb` 一条文案变化。**收口真值**：待发版后回填——`release:` 提交 hash＋轻量 tag `v0.72.0`，本地/远端四值逐项相等，按纪律随下一轮带上；上版 v0.71.0 真值 `f7c87e9`（全 `f7c87e93e094de2974703d4ae50b63c49b3b8b9b`）随本轮带上。完整理由见 `docs/requirements.md` 十四节「变更记录」252–258 与本轮回填 259。 **收口真值（v0.73 轮回填）**：`release:` 提交 `251b023`（全 `251b02375cdce319d1920433a517f71b65df9540`）＋轻量 tag `v0.72.0`，本地/远端四值逐项相等。
> **上版 `v0.71.0`**（2026-12-14，**Y 档 minor：`compare`（`cmp`）新增 `--data` 全表数据摘要比较**）。承接「分析评估下如何比对数据摘要？」的三点拍板（命令形态取 `compare --data`、接受「按列名配对＋Go 层规范编码」、默认全量精确非采样），变更记录 250 代码轮已落地，本轮发版兑现。① **算法**：新文件 `internal/compare/data.go` 实现顺序无关累加器 `Digest`——每行先 sha256，拆 4×uint64 各模梅森素数 `2^61-1` 累加（加法交换律⇒不需要主键／`ORDER BY`／依赖引擎排序规则，跨引擎排序与 NULL 次序差异不产生假差异；加法而非 XOR⇒重复行按次累加），输出「行数＋4 段 16 进制摘要」。② **规范编码**：按左表列序、每 cell 为 `tag＋4 字节长度＋payload`，按类型族分派（integer 走 `big.Int`、decimal 去尾零／展平科学计数、float `g,-1,64`、bool 折叠、binary 原字节、文本／JSON／时间统一 UTC RFC3339Nano），`NULL` 独立 tag 与空串区分；两侧用左表列类型判定，跨引擎拼写差异不影响。③ **列配对**：`DigestColumns` 按列名大小写不敏感取共有列、按左表序、剔除 `--ignore-columns`，空集报错；`dataSelect` 按引擎 quote 标识符（MySQL/DM 带 schema）。④ **比较与呈现**：`CompareData` 判行数＋摘要；`Report.Data *DataComparison`（nil＝未开启，结构报告字节不变），`renderData` 追加 `Data digest (full table, order-independent)` 段与 `MATCH`/`DIFFER`；行数不同直接判差异。⑤ **退出码**：`--fail-on-diff` 同时覆盖数据差异（CI 不会因「结构同、数据异」误放行）；`report.Same` 保持结构语义，数据判定独立存 `Data.Same`。⑥ **无环境变量**：沿用「环境变量仅明确支持才提供」规矩。**五面契约（相对 v0.70.0）**：面①帮助面变（compare Long＋新 flag）、面②报告内容变（数据摘要段，走 stdout 非产物文件）、面③退出码枚举形态变（`--fail-on-diff` 覆盖数据差异）、面⑤服务端语句变（新增全表 SELECT）；面④ `IMEX_*` 枚举不变 ⇒ Y 档 minor `0.70.0 → 0.71.0`。验证：gofmt 0、`git diff --check` 0、`go vet ./...` 净、`go test -race ./...` 13 包全绿、`go build` 成；oracle `## compare` 的 Long/Flags 段与二进制逐字节 MATCH；真机 MySQL 8.0——相同数据 MATCH、单格／行数／NULL-vs-空串变更 DIFFER、反序插入 MATCH、忽略差异列 MATCH、`--fail-on-diff` 数据差异退 3、`--show-same` 共存、默认无摘要段零回归。**收口真值（v0.72 轮回填）**：`release:` 提交 `f7c87e9`（全 `f7c87e93e094de2974703d4ae50b63c49b3b8b9b`）＋轻量 tag `v0.71.0`，本地/远端四值逐项相等。完整理由见 `docs/requirements.md` 十四节「变更记录」250 与本轮回填 251。
> **上版 `v0.70.0`**（2026-12-14，**Y 档 minor：一次性兑现三轮 `compare` 能力扩充——表级属性比较、`--show-same`、忽略列表**）。承接功能扩充评估，用户依次点名「比表级属性」「支持--show-same」「忽略列表要支持」，三轮均为代码轮实现＋记账挂账（变更记录 246/247/248），本轮统一发版。① **表级属性**：`compare`（`cmp`）在列与索引之外新增表级 `charset`/`collation`/`comment` 三项比较——五引擎各加一条目录查询（`tableAttrQuery`），无行返回零值不报错；分级为「相同 Same／一侧空 Word／同引擎值不同 Diff／跨引擎值不同 Word」，注释按可移植文本严格比（非空不同为 Diff），跨引擎属性差异一律不触发 `--fail-on-diff`。② **`--show-same`**：`Render` 新增开关，默认只列差异，加开关后匹配项以 `SAME` 行并入（Diff→Word→Same 排序），同构表由单行 `No differences.` 展开为完整表格；`Report` 新增 `SameFields` 承载匹配项，`Fields` 只含差异的既有契约不变；纯展示开关，摘要与退出码不变。③ **忽略列表**：`--ignore-columns`（按列名大小写不敏感整列跳过，含仅单侧存在的列）与 `--ignore-attrs`（九项白名单属性跨对象跳过），`StringSliceVar` 支持逗号分隔与重复；被忽略项连同计数一起移出报告，`--fail-on-diff` 读过滤后的 Diff 不会误报；未知属性名用法错误退出 2，生效清单以 WARN 记日志；三者均无环境变量（沿用「环境变量仅明确支持才提供」规矩）。**五面契约（相对 v0.69.1）**：面①帮助面变（Short/Long、root 摘要、三个新 flag）、面②报告内容变（表级属性行／SAME 行／忽略裁剪，报告走 stdout 非产物文件）、面③退出码枚举形态变（三个新 flag 的用法错误 exit 2）、面⑤服务端语句变（compare 新增第三次目录查询）；面④ `IMEX_*` 枚举不变（三个新 flag 都无环境变量）⇒ 按纪律 1「任一面变即 ≥Y」Y 档 minor `0.69.1 → 0.70.0`。验证：gofmt 0、`git diff --check` 0、`go vet ./...` 净、`go test -race ./...` 13 包全绿；真机 MySQL 8.0 逐场景——同构表 19 same、同引擎 collation+comment 变更恰 2 条 `DIFF table` 且 `--fail-on-diff` 退 3、`--show-same` 展开 19 条 SAME 且摘要不变、忽略 comment+collation 使 `17 same/2 diff` 变 `13 same/0 diff` 且 `--fail-on-diff` 退 0、忽略 name 列使 `18 same/1 diff` 变 `11 same/0 diff`、未知属性退 2、生效清单 WARN 记录；oracle Long/Flags 段与二进制逐字节一致。**收口真值**：待发版后回填——`release:` 提交 hash＋轻量 tag `v0.70.0`，本地/远端四值逐项相等，按纪律随下一轮带上；上版 v0.69.1 真值 `25b644e`（全 `25b644eb3c329637d50cfab3a9714d288276e52b`）随本轮带上。完整理由见 `docs/requirements.md` 十四节「变更记录」246/247/248 与本轮回填 249。 **收口真值（v0.71 轮回填）**：`release:` 提交 `344d949`（全 `344d949e96fb9d2dfe0e0dab74538041839e606d`）＋轻量 tag `v0.70.0`，本地/远端四值逐项相等。
> **上版 `v0.69.1`**（2026-12-12，**Z 档 patch：纯文档，回填 `v0.69.0` 收口真值**）。本轮产品代码零改动、工作区干净；按惯例兑现 v0.69.0 发版时留下的「收口真值随下一轮带上」动作——把 `release:` 提交 `a4bbe75`（全 `a4bbe75ae834b53053151c50c8f2a4bf09b76581`）＋轻量 tag `v0.69.0` 回填 README 版本头、CONTEXT 六十九节与 requirements 变更记录 245，标注本地/远端四值逐项相等。**五面契约全不变**（产物字节、帮助面、退出码、`IMEX_*`、服务端语句）、二进制产物逐字节相同 ⇒ Z 档 patch `0.69.0 → 0.69.1`。验证：gofmt 0、`git diff --check` 0、`go vet ./...` 净、`go test -race ./...` 13 包全绿。**收口真值**：待发版后回填——`release:` 提交 hash＋轻量 tag `v0.69.1`，本地/远端四值逐项相等，按纪律随下一轮带上；上版 v0.69.0 真值 `a4bbe75`（全 `a4bbe75ae834b53053151c50c8f2a4bf09b76581`）随本轮带上。功能与定级见下方上版横幅。 **收口真值（v0.70 轮回填）**：`release:` 提交 `25b644e`（全 `25b644eb3c329637d50cfab3a9714d288276e52b`）＋轻量 tag `v0.69.1`，本地/远端四值逐项相等。

> **上版 `v0.69.0`**（2026-12-12，**Y 档 minor：把 `--compress` 与 `--parquet-compression` 合并为单一 `--compress`，按 `--format` 分派压缩机制**）。用户裁定「选项统一成一个，根据不同的 format 做对应的压缩」，并明确三项：值域取并集 `none/snappy/zstd`；DEL/SQL 文件级压缩**同时支持 zstd 与 snappy**；parquet 导入**接受但忽略** `--compress`（codec 从 footer 自读）；旧 `--parquet-compression` **移除**（不留别名）。实现（`feat(compress)` 提交 `e85113f`）：`internal/config` 统一 `Compressions()/ValidCompression()/CompressFile()` 与后缀 `.zst`/`.snz`，删 `ParquetCompression*` 常量/字段与作用域拒绝项，compress 成为全格式通用选项；`export/compress.go` 支持 zstd/snappy 两种单帧且对 parquet 跳过文件级包装（否则帧尾会破坏 footer）；`export/parquet_writer.go` 与 `import/compress.go` 共用同一值，import 侧按 codec 分派解码器、parquet 走 accept-but-ignore；cmd 删旧 flag 与 `validateParquetCompression`，校验收敛为单一 `validateCompression`。**五面契约（相对 v0.68.0）**：面①帮助面变（flag 集合与文案、值域）、面③退出码枚举形态变（旧 `--parquet-compression` 变 unknown flag、snappy 进入 `--compress` 值域）、面②默认产物字节不变（`none` 逐字节不变，新增 snappy 文件帧/页 codec）、面④ `IMEX_*` 枚举不变（未新增环境变量）、面⑤服务端语句不变 ⇒ 按纪律 1「任一面变即 ≥Y」Y 档 minor `0.68.0 → 0.69.0`。**验证**：真机 MySQL 8.0，DEL/SQL/Parquet × 三档导出成功，snappy 魔数 `ff060000 sNaPpY`、zstd `28b52ffd`、parquet 仍 `PAR1` 开头，snappy/zstd 文件解压后与 `none` **逐字节相同**，parquet footer codec 为 `UNCOMPRESSED/SNAPPY/ZSTD`，三格式三档导入均回 4 行，`.zst`/`.snz` 自动后缀推断与显式覆盖生效，并行与单线程压缩产物 SHA256 全同；gofmt 0、`git diff --check` 0、`go vet ./...` 净、`go test -race ./...` 13 包全绿。**收口真值**：待发版后回填——`release:` 提交 hash＋轻量 tag `v0.69.0`，本地/远端四值逐项相等，按纪律随下一轮带上；上版 v0.68.0 真值 `753abfe`（全 `753abfe4d38b4c316972ace3cff3405358ed5a53`）随本轮带上。完整理由见 `docs/requirements.md` 十四节「变更记录」244（本轮落地）。**收口真值（v0.70 轮回填）**：`release:` 提交 `a4bbe75`（全 `a4bbe75ae834b53053151c50c8f2a4bf09b76581`）＋轻量 tag `v0.69.0`，本地/远端四值逐项相等。

> **上版 `v0.68.0`**（2026-12-12，**Y 档 minor：移除 `--compress` 的 `IMEX_COMPRESS` 环境变量覆盖**）。本轮一笔代码改动（`fix(cmd)` 提交 `8805900`），用户明确「不需要 imex compress 环境变量。特别注意环境变量只有我明确支持才需要支持」——撤销 v0.67.0 中擅自加入的 `IMEX_COMPRESS`，确立**环境变量仅在用户明确支持时才提供**的项目规矩。`--compress` 恢复为只有显式 flag 一种来源：导出 `显式 --compress > none`、导入 `显式 --compress > 按 .zst 后缀推断`，flag 名/默认值/产物字节/校验行为全部不变；`cmd/compress.go` 的 `resolveCompress(flag, fallback)` 简化为两源，新增 `TestResolveCompressIgnoresEnvironment` 固化「即使环境存在 `IMEX_COMPRESS` 也必须被忽略」。**五面契约（相对 v0.67.0）**：面①帮助面变（两个 flag 文案去掉 `also IMEX_COMPRESS`）、面④ `IMEX_*` 枚举变（移除 `IMEX_COMPRESS`）、面②产物字节不变、面③退出码枚举不变（非法值仍用法错误退出 2）、面⑤服务端语句不变 ⇒ 按纪律 1「任一面变即 ≥Y」Y 档 minor `0.67.0 → 0.68.0`。验证：gofmt 0、`git diff --check` 0、`go vet ./...` 净、`go test -race ./...` 13 包全绿；v0.67.0 的 zstd 往返/字节一致/导入回库等端到端结论不受影响（本轮只删环境变量入口、不碰读写链）。**收口真值**：待发版后回填——`release:` 提交 hash＋轻量 tag `v0.68.0`，本地/远端四值逐项相等，按纪律随下一轮带上；上版 v0.67.0 真值 `57ae5ba`（全 `57ae5ba5d7981bb052c4f78db9884087e28b8f50`）随本轮带上。完整理由见 `docs/requirements.md` 十四节「变更记录」243（本轮落地）。


## 目录

**使用文档（当前行为）**

- [特性](#特性) — 能力与五引擎口径
- [安装](#安装) — 源码构建、交叉编译、发布矩阵
- [快速开始](#快速开始) — 最短上手路径
- [命令说明](#命令说明) — 命令、全部选项、环境变量、输出通道
- [高级用法](#高级用法) — 并行分片、列映射、分隔符、口令加密、SQL 回显
- [文件格式示例](#文件格式示例) — DEL / SQL / Parquet 产物样例

**历史版本记录**（v0.6.0 → v0.38.0，共 22 节，**不代表当前行为**）

- [最近三版摘要](#历史版本记录) — 本文末尾
- [全部 22 节全文](docs/CHANGELOG.md) — 逐版修复／功能记录，完整理由见 `docs/requirements.md` 十四节「变更记录」

**仓库信息** — [项目结构](#项目结构) · [技术栈](#技术栈) · [许可证](#许可证)

## 特性

- **多种导出格式**：支持 DEL（定界 ASCII）、SQL 和 Parquet 格式
- **并行分片导出**：基于主键/唯一索引的多线程并行导出，大幅提升大表导出性能；每个分片写独立临时文件、全部结束后按序合并并原子重命名，消除单一 writer 的队头阻塞
- **并行导入**：支持多线程并行导入数据
- **Pipeline 模式**：导入导出采用 goroutine → channel → goroutine 流水线架构，提升吞吐量
- **联合主键支持**：完整支持复合主键的并行分片导出
- **复杂 SQL 智能检测**：集成 Vitess SQL 解析器，自动检测 JOIN 查询并降级为单线程导出，单表查询自动分片并行
- **灵活的导入模式**：INSERT / INSERT_UPDATE / REPLACE
- **列映射导入**：支持文件列到表列的自定义映射（DB2 风格），可按位置或按名称映射
- **元数据查询**：`imex list` 只读查看库、表、视图、列、索引、触发器、例程与事件，结果按对齐表格输出，可写 `--output` 文件
- **对象定义导出**：`imex show sche|tab|view|trg|evt|proc|func <名称>` 打印单个对象在服务器上的 `CREATE` 语句原文，只补终止符，不重写文本
- **自定义分隔符**：支持单字符、多字节、十六进制格式
- **无包裹符模式**：支持导入导出不使用字符串定界符的纯分隔符文件
- **OceanBase 兼容**：MySQL 模式共用同一套协议、语句与文件格式，不做服务端类型探测（探测的唯一消费者随 `LOCK TABLES` 一起删除，见变更记录 72/73）
- **云环境连接加固**：驱动层 socket 超时 + 连接池 TTL + 事务空闲提交 + 瞬断自动重试，规避 LB/NAT 静默回收
- **日志文件**：`--messages` / `-m` 把本次运行的命令行日志与错误追加到该文件（终端不再打印；文件可保留多次运行的记录）；它**不接管结果**——`list`/`show`/`exec` 的结果仍去 `stdout`，或去 `--output` 指定的文件
- **可调进度节奏**：`--progress-interval` 控制定时进度日志的间隔（默认 5 秒，下限 100ms；进度记录没有关闭开关）
- **流式处理**：支持 GB 级大文件，不在内存中缓存全量数据
- **批量优化**：导入使用批量 INSERT（1000 行/批次），提升写入性能
- **单行 SQL 布局**：`--format sql` 默认每行一条 INSERT，文件逐行可切分；攒批统一由导入侧按 `--batch-size` 完成，导出侧的 `--extended-insert` 只用于换取更小的文件体积
- **低开销 DEL 解析**：定界符预计算、读取路径不做无效字节↔字符串转换，单线程解析开销降低后并行导入才有效扩展
- **密码加密**：PBKDF2-HMAC-SHA256 派生密钥 + AES-256-GCM 加密密码，避免在 ps 命令中泄露明文
- **连接参数可走环境变量**：`IMEX_ENGINE`/`IMEX_HOST`/`IMEX_PORT`/`IMEX_USER`/`IMEX_PASSWORD`/`IMEX_DATABASE` 为六个连接选项供值——`--engine` 必输（`-E` 或 `IMEX_ENGINE` 至少给一个，都不给即退出 2），其余五项有内置默认值；命令行显式写下的选项始终优先；日志只记变量名、不记取值。`IMEX_HOST`／`IMEX_PORT` 同样支持逗号分隔的多地址。
- **五引擎**：`--engine` 为必输项，取 `mysql`、`pg`、`dm`、`gauss` 或 `mssql`（`-E` 或 `IMEX_ENGINE` 至少给一个）。PostgreSQL 走 `github.com/jackc/pgx/v5`，`export`/`import` 支持 `-f del|sql|parquet`（`-f sql` 由 `--sql-dialect pg` 产出方言匹配的 SQL）、`--session-var`（与 MySQL 同一口径）、导入侧 `--mode insert|replace|insert_update` 与 `--threads`，导出侧 `--threads 1–256` 并行分片导出（见「PostgreSQL 引擎」），`list` 给七个对象；`show` 现从系统目录重建对象定义（`tab`/`view`/`trg`/`proc`/`func` 五类可用，`evt` 因 PostgreSQL 无事件调度器仍在连库前退出 `2`）；`--blob-encoding raw` 在连库前退出 `2`。达梦 DM8 走 `gitee.com/chunanyong/dm`、恒以 Oracle 兼容模式连接，`export` 支持 `-f del|sql|parquet`（`--threads 1–256` 并行分片导出，见「达梦引擎」）、`import` 支持 `-f del|sql|parquet` 的 `--mode insert|replace` 与 `--threads`，`list` 给八个对象（除 `events` 外全部），`show` 现走 Oracle 模式的 `DBMS_METADATA.GET_DDL`（`tab`/`view`/`trg`/`proc`/`func` 五类可用，`evt` 因无事件调度器退出 `2`），`--session-var` 现按达梦语法翻译为 `ALTER SESSION SET '<参数名>' = <值>`、在每条新物理连接上执行（见「会话变量」与「达梦引擎」）。GaussDB / openGauss（`gauss`，别名 `gaussdb`／`opengauss`）复用同一条 pgx 连接与 PG 语法：`export`/`import` 支持 `-f del|sql|parquet`（`-f sql` 的 `auto` 方言落 PG 语法）、`--threads` 并行分片、`--mode insert|replace`（`insert_update` 因服务端无 `ON CONFLICT` 在连库前退出 `2`），`list` 给八个对象、`show tab` 走原生 `pg_get_tabledef`（其余 kind 在连库前退出 `2`）（见「GaussDB / openGauss 引擎」）。Microsoft SQL Server（`mssql`，别名 `sqlserver`／`sqlsrv`）走官方 `github.com/microsoft/go-mssqldb` 纯 Go TDS 驱动、无 CGO 依赖：一期支持 `export` 的 `-f del|parquet`（`--threads` 并行、`-f sql` 在连库前退出 `2`）、`import` 的 `-f del|parquet` 与 `--mode insert|replace`（`insert_update` 需 MERGE，本期退出 `2`）、`list` 给八个对象（`events` 退出 `2`），`show` 本期退出 `2`；`--blob-encoding raw` 退出 `2`。**`--engine` 必输**，由短选项 `-E` 或环境变量 `IMEX_ENGINE` 给出，两者都不给即在校验第一步以退出码 2 报 `--engine is required (give -E/--engine or set IMEX_ENGINE)`
- **单一二进制**：纯 Go 实现，无 CGO 依赖

## 安装

### 从源码编译

```bash
git clone <repository-url>
cd imex
go build -o imex
```

### 使用 Makefile

```bash
make build          # 编译当前平台二进制 → bin/imex
make linux          # 交叉编译 Linux amd64
make build-all      # 交叉编译发布平台（Linux amd64 / Windows amd64）
make build COMPRESS=1  # 编译后自动 upx 快速压缩（-1，需安装 upx；未装则跳过）
make compress       # 单独对 bin/ 现有产物运行 upx -1
```

### 测试

```bash
make test           # 离线单元/往返测试（不需要数据库）
```

真实数据库端到端测试默认跳过，需要提供已存在库的 DSN（表会按测试名唯一创建并在结束时删除）：

```bash
docker run -d --name imex-mysql -e MYSQL_ROOT_PASSWORD=secret \
  -e MYSQL_DATABASE=imex_it -p 3306:3306 mysql:8.0
IMEX_TEST_DSN='root:secret@tcp(127.0.0.1:3306)/imex_it' make test-live
```

覆盖 DEL/SQL/Parquet 往返、insert/insert_update/replace 模式、列映射、并行导出与并行导入、日志文件。

另有两个可选的活体门，各自覆盖一条只在真床上才成立的路径；两个都给了就在同一次 `make test-live` 里一起跑，没给的用例自己跳过：

```bash
# PostgreSQL 端到端（URL 形式，必须带口令与库名）
IMEX_TEST_PG_DSN='postgres://user:pass@127.0.0.1:5432/db?sslmode=disable' make test-live
# 达梦 → MySQL 的跨语法定义重建（变更记录 194 那七步；源与目标两侧都要有床）
IMEX_TEST_DM_DSN='dm://SYSDBA:pass@127.0.0.1:5236/IMEXIT' \
IMEX_TEST_DSN='root:secret@tcp(127.0.0.1:3306)/imex_it' make test-live
```

`IMEX_TEST_DM_DSN` 的形状就是工具自己写出的达梦 DSN（用户名与口令原样、不做百分号解码，因此口令含字面 `?` 无法表示；path 是夹具所在的 schema）。该门自己建 18 列夹具与五枚拒绝夹具：打印定义 → 让真 MySQL 收下那份字节 → 数据搬迁 → 两份 DEL 逐格比对 → 五格「打印不了就点名」的拒绝。MySQL 侧账号需要对一个与达梦 schema 同名的库有建库权限，因为重建出的 `CREATE TABLE` 自带源 schema 限定（那正是 `-o` 产物能直接喂给客户端的前提）。

### 交叉编译

工具为纯 Go 实现、无 CGO 依赖，构建时强制 `CGO_ENABLED=0`，产物为静态链接二进制，可在任意 Linux 发行版直接运行，无需目标平台 C 工具链：

```bash
# 仅 Linux
make linux
# 产物：bin/imex-linux-amd64

# 发布矩阵（Linux amd64 + Windows amd64）
make build-all
# 产物：bin/imex-linux-amd64 + bin/imex-windows-amd64.exe

# 指定单平台（发布矩阵之外的架构按需自行产出）
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -o imex .
```

`make build-all` 只产出 Linux amd64 与 Windows amd64，不再构建 darwin 目标，也不产出 Linux arm64。macOS、ARM 服务器等环境同样是纯 Go 可直接编译：macOS 在本机执行 `make build` 即得 `bin/imex`，ARM64 Linux 用上面的单平台命令，只是发布包不再附带这些预编译产物。

版本信息通过 ldflags 注入 `cmd` 包，`imex version` 可打印版本、Git commit、构建时间与 Go 版本；该子命令只写标准输出、不产生任何日志记录，可直接接管道与 `grep`。

### Docker

```bash
docker build -t imex:latest .
```

## 快速开始

### 导出数据

```bash
# 导出整张表到 DEL 格式
imex export -h 127.0.0.1 -u root -p password -D mydb \
  -o /backup/users.del \
  -q "SELECT * FROM users"

# 导出为 SQL 格式
imex export -h 127.0.0.1 -u root -p password -D mydb \
  -o /backup/users.sql -f sql \
  -q "SELECT * FROM users"

# 导出为 Parquet 格式
imex export -h 127.0.0.1 -u root -p password -D mydb \
  -o /backup/users.parquet -f parquet \
  -q "SELECT * FROM users"

# 自定义分隔符（制表符分隔）
imex export -h 127.0.0.1 -u root -p password -D mydb \
  -o /backup/users.tsv \
  --col-del "\t" --char-del '' \
  -q "SELECT * FROM users"
```

### 导入数据

```bash
# 从 DEL 文件追加数据
imex import -h 127.0.0.1 -u root -p password -D mydb \
  -i /backup/users.del \
  -t users

# 使用 insert_update 模式（插入或更新）
imex import -h 127.0.0.1 -u root -p password -D mydb \
  -i /backup/users.del \
  --mode insert_update \
  -t users

# 自带结构的 SQL：建表语句由 `imex show tab` 取，数据由 export 取，拼起来是一份完整 dump
imex show tab users -h 127.0.0.1 -u root -p password -D mydb \
  -o /backup/users_ddl.sql
imex export -h 127.0.0.1 -u root -p password -D mydb \
  -o /backup/users_data.sql -f sql -q "SELECT * FROM users"
cat /backup/users_ddl.sql /backup/users_data.sql > /backup/users.sql
# 这份拼接文件交给标准 mysql 客户端可一次建表并灌数据；imex import 不重放 DDL，
# 它跳过文件里的 CREATE 语句，只导入 INSERT，因此要先用上面的 DDL 把表建好，再以 insert 模式导入
imex import -h 127.0.0.1 -u root -p password -D mydb \
  -i /backup/users.sql -f sql \
  --mode insert -t users
```

## 命令说明

### 帮助语言（--help）

`--help` 页面随系统区域设置自动切换语言：

| 条件 | 帮助语言 |
|------|----------|
| `LC_ALL` 或 `LANG` 为 `zh_CN`（可带 `.UTF-8` / `.GBK` 等编码后缀，如 `zh_CN.UTF-8`） | 中文 |
| 其它一切情况（`zh_TW`、`zh_HK`、`zh`、`en_US`、`C`、`POSIX`、未设置等） | 英文 |

`LC_ALL` 优先于 `LANG`；显式设置的 `LC_ALL=C` / `POSIX` 会覆盖 `LANG` 而不回退。中文帮助覆盖命令简介、长说明、flag 描述与示例。**语言切换只作用于 `--help`**：版本信息、日志、错误、报告等运行时输出一律保持英文，不受区域设置影响。

命令与子命令的**简称（alias）在英文和中文帮助里都会显示**——「可用命令」列表中呈现为 `compare, cmp`、`export, exp`、`function, func` 等，Short 列按含简称的最长名字对齐。英文帮助的文本与英文基线逐字节一致（见 `docs/cli-oracle.txt`），仅可用命令列表增加了简称显示。

### export - 数据导出

```bash
imex export [连接选项] [导出选项] [修饰选项] --query "<SELECT SQL>"
```

**连接选项：**

| 选项 | 短选项 | 说明 | 环境变量 | 默认值 |
|------|--------|------|----------|--------|
| `--engine` | `-E` | 数据库引擎（**必输**：`-E` 或 `IMEX_ENGINE` 至少给一个，都不给即退出 2）：`mysql`、`pg`（PostgreSQL，经 `jackc/pgx/v5`）、`dm`（达梦 DM8，经 `gitee.com/chunanyong/dm`，恒以 Oracle 兼容模式连接；`dameng` 是同一个取值的别名）、`gauss`（GaussDB / openGauss，同一条 pgx 连接，`gaussdb`/`opengauss` 是同一个取值的别名）或 `mssql`（Microsoft SQL Server，经 `github.com/microsoft/go-mssqldb` 纯 Go 驱动；`sqlserver`/`sqlsrv` 是别名），取值不区分大小写、裁两端空白；`pg` 的能力面与被拒选项见「PostgreSQL 引擎」一节，`dm` 见「达梦引擎」一节，`gauss` 见「GaussDB / openGauss 引擎」一节，`mssql` 的一期能力见「特性」节 | `IMEX_ENGINE` | 必输（无默认） |
| `--host` | `-h` | 数据库主机地址；可逗号分隔给多个（多地址见下方说明） | `IMEX_HOST` | `127.0.0.1` |
| `--port` | `-P` | TCP/IP 端口；可逗号分隔给多个：1 个广播到所有主机，N 个与 N 个主机一一对应（`--engine pg` 时默认 `5432`，`--engine dm` 时默认 `5236`，`--engine mssql` 时默认 `1433`） | `IMEX_PORT` | `3306` |
| `--user` | `-u` | 数据库用户名（支持 OceanBase 格式，见下方说明）；`--engine dm` 时它就是达梦的账号，不能为空，为空在建连之前退出 2 | `IMEX_USER` | `root` |
| `--password` | `-p` | 数据库密码 | `IMEX_PASSWORD` | 空 |
| `--database` | `-D` | 数据库名；`--engine dm` 时它是模式名，既写进驱动的 `schema` 参数，也是目录查询过滤的 `OWNER` | `IMEX_DATABASE` | 空 |
| `--session-var` | | 导出前设置的会话变量（`name=value`，可重复，见下方说明）；三个引擎均生效、每条新物理连接各执行一组语句：MySQL 走 DSN 参数、`--engine pg` 执行 `SET name = value`、`--engine dm` 翻译成 `ALTER SESSION SET '<参数名>' = <值>` | | 空 |
| `--connect-timeout` | | 建连（TCP dial）超时，落到驱动的 `timeout` | | `5s` |
| `--socket-read-timeout` | | 单次 socket 读超时，落到驱动的 `readTimeout` | | `300s` |
| `--socket-write-timeout` | | 单次 socket 写超时，落到驱动的 `writeTimeout` | | `300s` |

`--engine`、`--password` 与 `--database` 都必输：`--engine` 无默认值、须由 `-E` 或 `IMEX_ENGINE` 给出，三者任一缺失即是用法错误、退出码 `2`（缺引擎的提示为 `--engine is required (give -E/--engine or set IMEX_ENGINE)`）；缺口令时的提示同时点名两个来源（`--password is required (or set IMEX_PASSWORD)`）。`--host` 与 `--user` 有内置默认值（`127.0.0.1`、`root`），只有把它们**显式写成空值**（`-h ""`、`-u ""`）才会被判为缺失并以退出码 `2` 拒绝，此时不会回落到 `IMEX_HOST`/`IMEX_USER`（见「连接信息来自环境变量」）。

由于 `-h` 被 `--host` 占用，帮助短选项为 `-?`。

**多地址（轮询 + 故障切换）：**

`-h`／`-P` 与 `IMEX_HOST`／`IMEX_PORT` 都接受逗号分隔的列表：

```bash
# 两个地址共用端口 3306
imex export -h 10.0.0.1,10.0.0.2 -P 3306 -u root -p pass -D mydb \
  -o /tmp/users.del -q "SELECT * FROM users"

# 一一对应：10.0.0.1:3306 与 10.0.0.2:3307
imex export -h 10.0.0.1,10.0.0.2 -P 3306,3307 -u root -p pass -D mydb \
  -o /tmp/users.del -q "SELECT * FROM users"
```

端口给 **1 个**就广播到所有主机，给 **N 个**必须与 N 个主机一一对应；其余数量、空地址项、非数字或越界端口都是用法错误、退出码 `2`。每次新建连接按轮转顺序取一个地址——主连接、分片导出与并行导入 worker 依次分摊到各节点；拨号或登录失败自动尝试下一个地址，全部失败才报错并列出每个地址的失败原因。单地址输入的产物、config 记录、错误与下发 SQL 与之前逐字一致；多地址运行的 `export config`／`import config` 记录多一个 `endpoints` 键列出全部地址。

**OceanBase 用户名格式支持：**

用户名支持包含特殊字符的 OceanBase 格式，包括：
- 二段式：`root@sys`
- 三段式：`root@sys#obcluster`
- 带集群 ID：`root@sys#obcluster:id`

示例：
```bash
# OceanBase 二段式用户名
imex export -h ob-host -u "root@sys" -p password -D mydb -o /backup/users.del -q "SELECT * FROM users"

# OceanBase 三段式用户名
imex export -h ob-host -u "root@sys#obcluster" -p password -D mydb -o /backup/users.del -q "SELECT * FROM users"

# OceanBase 带集群 ID 的用户名
imex export -h ob-host -u "root@sys#obcluster:id" -p password -D mydb -o /backup/users.del -q "SELECT * FROM users"
```

**会话变量（`--session-var`）：**

在导出/导入开始前为数据库连接设置会话变量（如 `sql_mode`、`foreign_key_checks`、OceanBase 的 `query_timeout` 等），export 与 import 子命令均支持，可重复传入：

```bash
imex export ... --threads 4 \
  --session-var "sql_mode=STRICT_TRANS_TABLES,NO_ZERO_DATE" \
  --session-var foreign_key_checks=0 \
  -q "SELECT * FROM users"
```

- 变量在**每一条新建物理连接**上生效，不受连接池复用影响，三个引擎走三条通道：MySQL 侧由驱动把这些值放进 DSN 附加参数、在建连时自动执行对应 `SET`；`--engine pg` 由 pgx 的 AfterConnect 钩子依次执行 `SET name = value`；`--engine dm` 由装饰过的 `driver.Connector` 依次执行 `ALTER SESSION SET '<参数名>' = <值>`。都是「每连接一组语句」（按变量名排序），因此主连接、并行导出的每个分片连接、并行导入的每个工作线程连接都一致生效。
- 值按 SQL 字面量自动处理（三个引擎共用 `internal/common/sessionvars.go` 这一份解析）：纯数字与 `ON/OFF/TRUE/FALSE/DEFAULT/NULL` 原样传入，其余加单引号（内部单引号双写）。值中禁止反引号、注释序列（`/*`、`--`）与反斜杠，防止破坏或注入 SET 语句。**DM8 例外**：真库实测其 `ALTER SESSION SET` 只稳定接受数值字面量——裸关键字报语法错误，非数字字符串对数值型参数不报错而静默写入无效值，故 dm 侧请用数值。
- 变量名须匹配 `[A-Za-z][A-Za-z0-9_]*`；与工具/驱动内部参数同名的会被拒绝，且**保留清单按引擎不同**：MySQL 侧是 go-sql-driver 的连接串词汇（`charset`、`parseTime`、`tls`、`timeout` 等，由方言层交出，`internal/backend/dsn_mysql.go`），pg 侧是 libpq/pgx 的连接关键字（`host`、`port`、`dbname`、`user`、`password`、`sslmode`、`connect_timeout` 等）加上工具自己掌控的 GUC（`client_encoding`、`statement_timeout`），清单由 `internal/backend/postgres.go` 交出；dm 侧是 `gitee.com/chunanyong/dm` 的 DSN 参数词汇（`compatibleMode`、`schema`、`connectTimeout`、`socketTimeout`、`dialName` 等），由 `internal/backend/dsn_dameng.go` 交出。这些保留名在连库之前即被 `parseSessionVars` 拒绝，因此解析器本身不认识引擎——它向方言层要一张表。连接/文件字符集由 `--default-charset` 统一掌管，会话级字符集变量 `character_set_client` / `character_set_connection` / `character_set_results` 在 MySQL 侧同样被拒绝——否则会以会话变量绕过该不变量（如 `character_set_results=gbk` 会转码二进制列造成损坏）。未知变量名会在连接阶段由服务端报错，便于尽早发现拼写错误。
- `--engine dm` 用的是 DM8 自己的会话参数写法：`ALTER SESSION SET '<参数名>' = <值>`（DISQL 里的 `SET` 是客户端显示开关，不是服务器会话设置）。参数名按 DM 的拼法书写（通常是大写下划线，如 `SORT_BUF_SIZE`、`RESULT_SET_LIMIT`、`HAGR_HASH_SIZE`），且只有 `V$PARAMETER` 中 `TYPE = SESSION` 的动态参数能在会话级修改；静态／只读参数与拼错的名字由服务端在建连阶段报错，与 MySQL 的 `Unknown system variable` 走同一路径。
- DM8 下 `ALTER SESSION SET` 被服务端拒绝时，错误一句话指认 `--session-var <参数名>` 与失败语句并**立即退出**（退出 1，不重试、多地址不换址、不聚合成 `all N addresses failed`）；错误只带参数名不带值，服务端原因原样透传。
- 运行日志只打印变量**名**（`names=[sql_mode foreign_key_checks]`），**不打印值**——值可能包含密码/密钥等敏感信息，与失败 SQL 默认脱敏的原则一致。

**字符集与二进制编码（`--default-charset` / `--blob-encoding`）：**

工具遵循 mysqldump 的字符集惯用法，存在两条**相互独立**的编码边界：

- **边界 A（文件 ↔ 工具）**：由 `--default-charset` 决定。它设定连接字符集（`SET NAMES`），连接字符集即等于文本列在文件中的编码——服务端把结果按此字符集送上线，导出器原样落盘，因此**文件编码 == `--default-charset`**。默认 `utf8mb4`。
- **边界 B（工具 ↔ 表列自身码页）**：由服务端在读取时自动转码，工具从不干预。文本列无论表中为何码页，导出时都会转换到 `--default-charset`。

由此，用户常见的「表是 GBK、想要 UTF-8 文件」场景**无需任何额外参数**：默认连接即 `utf8mb4`，GBK 列经服务端转码后文件就是 UTF-8；反向导入用同样的默认连接即对称还原。

`--default-charset` 取值（大小写与首尾空格容错，含 DB2 风格数字码页别名）：

| 值 | 说明 |
|----|------|
| `utf8mb4`（默认） | 等同于省略该参数 |
| `utf8` / `utf-8` / `utf8mb3` | UTF-8 |
| `ascii` / `us-ascii` / `384` | ASCII |
| `latin1` / `iso-8859-1` / `819` | Latin-1（单字节） |
| `gbk` / `936` / `1386` | GBK |
| `gb18030` / `5488` / `1392` | GB18030 |

这 16 个名字是 **MySQL 方言自己的词表**（`internal/backend/charset_mysql.go`，134 轮自 `cmd/validate.go` 下沉），`cmd` 只保留「不认识的字符集」那句文案与它在校验顺序里的位置；`--engine pg` 用的是另一张表，映射到 `client_encoding` 的五个名字（见下方「PostgreSQL 引擎」一节）；`--engine dm` 沿用这 16 个名字做**文件编码**的判定，但连接串里没有对应的字符集参数，服务端一侧的字符集由实例与角色配置决定（见下方「达梦引擎」一节）。

一旦 `--default-charset` 不是 `utf8mb4`，**二进制列（BLOB/BINARY/VARBINARY/BIT 等）自动以 `0x` 十六进制字面量写出**（等价 mysqldump `--hex-blob`，即本工具 `--blob-encoding hex`）：十六进制为纯 ASCII，既**字符集免疫**（不被连接转码破坏），又**自描述**（读取端凭 `0x` 前缀识别）。DEL 与 SQL 两种文本格式都采用同一 `0x` 表示。二进制列的编码由**单个** `--blob-encoding` 控制：`auto`（默认，由引擎与字符集判定）、`hex`（强制开启）、`raw`（强制原始透传，非 utf8mb4 下会打印告警，提示原始字节可能被转码损坏）。默认（utf8mb4、auto）下输出与旧行为逐字节一致。

导入侧会把 `0x` 还原成字节，但判定条件不同：**SQL** 格式中字符串一律带引号，因此只有**不带引号**的 `0x…` 令牌才被解码（引号内是普通文本）；**DEL** 格式多一层歧义（`--char-del ''` 时全是裸字段），因此要求**同时满足**「该字段无引号 + 目标列是二进制类型（导入前用 `information_schema` 查得）+ 令牌是合法偶数长度十六进制」。任一条件不满足就按原文处理——例如写入 varchar 列的 `"0xdead"` 仍是这 6 个字符。孤立 `0x` 解码为**空字节串**（与 NULL 区分）。

按格式的字符集限制（越界一律退出码 2）：

- `del`：允许全部字符集。DEL 的行/列/引号分隔符都是 ASCII 且位于多字节尾字节范围之外，GBK 等 MBCS 亦可安全承载。
- `sql`：仅允许**逐字节转义安全**的字符集（`utf8mb4`/`utf8`/`ascii`/`latin1`）。GBK/Gb18030 的尾字节可等于 `0x5C`(`\`)/`0x27`(`'`)，会破坏按字节的 SQL 转义，故被拒绝，请改用 `--format del`。
- `parquet`：列式二进制容器，没有"文件字符集"概念，指定非默认字符集会报错。

SQL 格式还会在文件头写出**自描述字符集**语句 `/*!40101 SET NAMES <charset> */;`（mysqldump `--set-charset` 风格）：标准 `mysql` 客户端在恢复时据此设定连接字符集；imex 自身的导入会跳过该行，改由 `--default-charset` 对齐字符集。导入端按目标列类型对 `0x` 值做十六进制还原后写入。

**导出选项：**

| 选项 | 短选项 | 说明 | 默认值 |
|------|--------|------|--------|
| `--output` | `-o` | 输出文件路径 | 无（必填） |
| `--format` | `-f` | 输出格式（del/sql/parquet） | `del` |
| `--compress` | | 统一压缩选项（`none`/`snappy`/`zstd`；无环境变量覆盖，仅显式 flag），**含义随 `--format` 走**：DEL/SQL → **文件级压缩帧**（整个输出流 header、全分片、footer 共用一帧，故并行与单线程产物逐字节相同；`zstd` 实测 254MB DEL → 61MB 即 4.13x，`snappy` 更快压缩比略低）；Parquet → **页压缩 codec**（写进 footer，读端自动解码）。默认 `none` 保持既有产物逐字节不变。旧的 `--parquet-compression` 已移除 | `none` |
| `--query` | `-q` | SQL SELECT 语句（支持 OceanBase / MySQL 优化器 hint）；写 `@文件` 时从该文件读取（读入后去掉首尾空白与结尾分号），要传以 `@` 开头的字面 SQL 用 `@@` 转义；必填 | 无 |
| `--messages` | `-m` | 把全部日志记录**追加**到该文件，终端不再打印（文件内容就是命令行日志本身；已存在的内容保留） | 空 |
| `--progress-interval` | | 定时进度日志的间隔（必须 > 0 且 ≥ 100ms，否则用法错误退出码 2） | `5s` |
| `--no-overwrite` | | 拒绝覆盖已存在的输出文件（默认允许覆盖；原名 `--no-replace`，已改名且不留别名） | `false` |
| `--threads` | | 并行导出 worker 数（1=不并行；上限 256）。**分片数由数据量和 `--shard-rows` 决定，与本值无关**——本值只限制同时导出的 worker 数（实际 worker 数取 `min(本值, 分片数)`）。每个 worker 全程一条连接，worker 数 + 1 超过服务端 `@@max_connections` 时在数据移动前记一条 `warn` | `1` |
| `--shard-key` | | 分片键列名（空=自动检测主键/唯一键）；**只有并行导出读取并校验它**——显式给出的列在表里不存在时为用法错误、退出码 2，自动检测失败仍回落单线程；`--threads 1` 或并行请求回落到单线程时该值不起作用，运行记一条 `warn` 并在配置记录标 `shard_key_ignored=true`（不改变退出码与产物） | 空 |
| `--shard-rows` | | 并行导出的**每片目标行数（步长）**（行数，≥0；`0`=用默认值 100 万），仅 `--threads>1` 读取。分片规划先用 `EXPLAIN` 估过滤后结果行数（MySQL `rows×filtered/100`、OceanBase `EST. ROWS`、PG JSON `Plan Rows`），`range 数 = ceil(估行/步长)`（受 `--max-shard-ranges` 上限约束，截断时同步放大步长），首片纯 `ORDER BY 分片键 LIMIT 步长-1,1`、后续 `key > 上次边界` 逐片 seek；估行不足一片、可空分片键、读不到 EXPLAIN 的引擎（达梦/SQL Server）降级单线程。**旧名 `--min-parallel-rows` 为已废弃别名**（帮助中隐藏、使用时打印 deprecated 警告），二者同时给出即用法错误退出码 2 | `1000000` |
| `--max-shard-ranges` | | 并行导出的**分片数硬上限**（1~256），仅 `--threads>1` 读取。命中上限时步长重算为 `ceil(估行/上限)`，避免尾片严重偏斜；探测次数 = 实际分片数 - 1，调小本值可减少探测往返但降低并发度 | `64` |
| `--snapshot-consistency` | | 读取前是否先在每条读连接上开启一致性快照。**默认关闭＝一条隔离级别语句都不发**（v0.45.0 起）：MySQL 不发 `SET TRANSACTION ISOLATION LEVEL REPEATABLE READ` 与 `START TRANSACTION WITH CONSISTENT SNAPSHOT`，pg／gauss 不发 `BEGIN ISOLATION LEVEL REPEATABLE READ`，dm 不发 `SET TRANSACTION ISOLATION LEVEL SERIALIZABLE`。理由见「导出的一致性快照」段；给出该选项即回到旧行为，服务端可见语句数为 `2×(1+分片数)`（`--threads 4` 实测 18 条） | 关 |
| `--batch-size` | | 读→写交接每批的行数（仅单线程导出流水线；与 `--threads>1` 同时显式给出即用法错误，退出码 2） | `1000` |
| `--pipeline-buffer` | | 读→写交接队列深度（批数；0=同步交接；仅单线程导出，与 `--threads>1` 同时显式给出即用法错误，退出码 2） | `10` |
| `--default-charset` | | 连接与输出文件字符集（见上方说明；utf8mb4/utf8/latin1/ascii/gbk/gb18030。`--engine pg` 时它映射为 `client_encoding`，只认五个名字，见「PostgreSQL 引擎」；`--engine dm` 时它只管产物文件的文本编码，连接串里没有对应参数，见「达梦引擎」） | `utf8mb4` |
| `--blob-encoding` | | 二进制列编码：`auto`（默认，由引擎与字符集判定）、`hex`（强制 `0x` 十六进制字面量）、`raw`（强制原始透传，非 utf8mb4 下可能损坏并打印告警）；仅 DEL/SQL 文本格式，`--format parquet` 下显式传入报错。**`-f sql` 时产物语法优先**（自 `v0.50.0`）：`--sql-dialect` 落到 pg 或 dm 语法时二进制列一律写成该语法的十六进制字面量（pg `"\x.."::bytea`、dm `HEXTORAW("..")`），`raw` 与 `auto` 在这条路上被覆盖并打印一条 INFO——原始字节进 pg/dm 的字符串字面量要么被拒（pg 裸 NUL 报 `SQLSTATE 22021`）要么不可回放；MySQL 语法仍可 `raw`。配置记录里的 `hex_blob` 字段按**实际落盘**写，与产物一致 | `auto` |
> Parquet 压缩取舍（30 万行实测）：`snappy` 导出耗时约 +4%，文本类数据体积约为原来的 1/10；`zstd` 更小（同一份数据约为 1/58）但耗 CPU 与内存明显更多，**不可压缩数据**（已随机的二进制）三者体积接近，压缩纯属浪费。导入侧三种编码耗时与内存几乎一样（编解码器从 footer 读，无需选项）。

> 提示：DEL/Parquet 文件的列头取自查询结果集的列名。若 `--query` 含未起别名的表达式列（如 `SELECT 1, COUNT(*)`），导入时该列头（`1`、`COUNT(*)`）在目标表中不存在会报错，请为表达式列起别名（`SELECT 1 AS flag`）或导入时用 `--columns` 按位置指定目标列。

**DEL 格式修饰选项（仅 `--format del` 生效，与 `--format sql`/`parquet` 组合时显式报错，退出码 2）：**

| 选项 | 说明 | 默认值 |
|------|------|--------|
| `--char-del` | 字符串定界符；**空值**（`--char-del ''`）表示不使用定界符，字段裸写（旧的 `--no-char-del` 已合并进来） | `"` |
| `--col-del` | 列分隔符 | `,` |
| `--row-del` | 行分隔符 | `\n` |
| `--escape` | 转义符；**空值**（`--escape ''`）表示不转义，值原样写出（旧的 `--no-escape` 已合并进来；含字符定界符的值在写出前被拒） | `"` |
| `--timestamp-fmt` | 时间戳格式（作用于 DATETIME/TIMESTAMP 列） | `yyyy-MM-dd HH:mm:ss` |
| `--date-fmt` | 日期格式（作用于 DATE 列） | `yyyy-MM-dd` |
| `--header` | 表头行开关：`on`（默认）输出列名首行、`off` 不输出 | `on` |

**全局选项：**

| 选项 | 说明 | 默认值 |
|------|------|--------|
| `--log-level` | 日志级别（debug/info/warn/error） | `info` |
| `--log-format` | 日志布局 `console`/`text`（亦 `IMEX_LOG_FORMAT`）；与 `--log-level` 同层同处 | `console` |
| `--error-stack` | 失败时打印完整调用堆栈（可用 `IMEX_ERROR_STACK=1`） | `false` |
| `--echo-sql-values` | 失败 SQL 回显与 `db interaction` 交互日志内联真实数据值（默认脱敏，可用 `IMEX_ECHO_SQL_VALUES=1`；开启后真实值进入 stderr 与 `--messages` 文件） | `false` |
| `--no-sql-tag` | 不在工具主动执行的语句前加 `/* imex:<commit> */` 归因注释（默认加，可用 `IMEX_NO_SQL_TAG=1`） | `false` |

**SQL 格式修饰选项：**

| 选项 | 说明 | 默认值 |
|------|------|--------|
| `--statement-size` | 单条 INSERT 语句最大字节数（只有 `--extended-insert` 时是攒批上限；默认单行布局下一行无法再拆，超过它只记一次告警） | `8388608`（8MiB） |
| `--extended-insert` | 把多行合并进一条 INSERT（按 `--statement-size` 分组，等价 mysqldump 默认行为）；若 `--statement-size` 低于单行语句宽度则一条也合不成，产物退回每行一条 INSERT 并记一次告警 | `false` |
| `--sql-dialect` | 指定 `-f sql` 产物写哪种 SQL 语法：`auto`（默认）跟随所连引擎——MySQL 引擎逐字节保持既有 MySQL 语法、PostgreSQL 与 GaussDB 引擎写 pg 语法、达梦写 dm 语法；`mysql`/`pg` 显式指定，**与连的哪个引擎无关**（一个 MySQL 库可以刻意产出 pg dump）。pg 语法用双引号标识符、`'\x..'::bytea` 表二进制、含控制字符的串写 `E'..'`、布尔写 `true`/`false`；MySQL 语法用反引号、`0x` 十六进制、反斜杠转义；dm 语法用双引号标识符、二进制 `HEXTORAW('..')`、串字面量只翻倍单引号且反斜杠与控制字符原样、布尔写 `1`/`0`。仅 `--format sql` 生效（其它格式下传入是用法错误退出 2）；非法值 `invalid --sql-dialect "x": must be one of auto/mysql/pg/dm` 退出 2。`--engine dm` 连接时 `auto` 落 dm 语法，`export -f sql` 与 `import -f sql` 双向可用（见「达梦引擎」）。**同一个选项名 `show` 也在用、但问的是另一件事**：那里它选定义打印成的语法（见「跨语法定义输出」） | `auto` |

> SQL 导出只写数据语句：逐行 `INSERT`，**不含任何前导，也不含任何 DDL**（历史上的 `SET NAMES` 前导已移除，以便同一份文件跨 MySQL/PostgreSQL/达梦 通用回放）。文件的另一半——建表语句——由 `imex show tab` 交回，它是本工具唯一读 `SHOW CREATE TABLE` 的地方，两者拼起来就是自带结构的 dump（见上文自带结构 SQL 示例与「show - 对象定义导出」一节）。`--create` 与 `--no-data` 已直接删除、不留别名，传入即 `unknown flag: --create` / `unknown flag: --no-data` 并退出 2（`--no-create`、`--single-row-insert` 此前已按同一口径移除）。因为产物只描述数据，`--format sql` 仍只接受单表查询：JOIN、`FROM a, b`、派生表 `FROM (SELECT …) t`、`WITH` CTE 都会在解析阶段报错并提示改用 `--format del`/`--format parquet`，报错发生在输出文件创建之前。`-q`（含 `-q @file` 从文件读入的语句）里若表名带了 schema（`db.tbl`），导出只按裸表名写 `INSERT`，并行路径的分片键探测、统计读取与采样边界仍以查询点名的 schema 为准（见「并行导出」一节），因此不会再出现把连接的 `--database` 二次拼接导致的 `Error 1054/1146`。导入侧 `--mode create` 已连同其建表语义一并移除（传入即 `invalid --mode "create"`，退出码 2）：imex 不重放 DDL，导入 SQL 文件时它跳过 `CREATE` 语句只灌 `INSERT`，要建表就先用 `show tab` 产出的 DDL 在目标库建好、再以 `--mode insert` 导入；`mysqldump` 等外部工具含 `CREATE TABLE` 的文件同样照此处理，建表交给标准客户端、imex 只负责数据。

### import - 数据导入

```bash
imex import [连接选项] [导入选项] [修饰选项]
```

连接选项与 export 子命令相同（`--engine`/`--host`/`--port`/`--user`/`--password`/`--database`/`--session-var`/`--default-charset` 以及 `--connect-timeout`/`--socket-read-timeout`/`--socket-write-timeout`），六个连接选项的环境变量形式同样可用（见「连接信息来自环境变量」）；`--engine`（`-E` 或 `IMEX_ENGINE`）、`--password` 与 `--database` 必填，`--host` 与 `--user` 走内置默认值，口径与 export 一致。导入时 `--default-charset` 须与当初导出所用的字符集一致（文件编码 == 连接字符集），否则文本列会被误解码；现行 SQL 产物已不含 `SET NAMES` 前导，imex 导入仍以本参数为准，读旧文件时那一行会被跳过。`--mode create` 已从所有引擎整体移除（传入即 `invalid --mode "create"`，退出码 2），建表交给你自己的客户端，imex 只灌数据。`--engine pg` 时 `--session-var` 与 MySQL 同一口径生效（每条新物理连接上执行 `SET name = value`，见「PostgreSQL 引擎」），`-f sql` 会被拒绝（退出码 `2`）；`--mode replace` 与 `--mode insert_update` 与 `--threads` 可用，但 replace 在 pg 侧只是 `DELETE FROM`（没有可关的引用检查）、insert_update 要求表上有一把唯一的键（见下）。`--engine dm` 时 `--session-var` 按 `ALTER SESSION SET '<参数名>' = <值>` 翻译生效（见上「会话变量」）且 `--mode insert_update` 同样退出 `2`，可用的是 `-f del|sql|parquet` 的 `--mode insert|replace`——`-f sql` 由方言感知的读取器回放同引擎的达梦 dump（见「达梦引擎」）。`--engine gauss` 与 pg 同一口径读 `-f sql`（PG 语法），`--mode insert_update` 因服务端没有 `ON CONFLICT` 在连库前退出 `2`，可用 `--mode insert|replace` 与 `--threads`（见「GaussDB / openGauss 引擎」）。

**导入选项：**

| 选项 | 短选项 | 说明 | 默认值 |
|------|--------|------|--------|
| `--input` | `-i` | 输入文件路径 | 无（必填） |
| `--format` | `-f` | 输入格式（del/sql/parquet） | `del` |
| `--compress` | | 统一压缩选项（`none`/`snappy`/`zstd`；无环境变量覆盖，仅显式 flag）。DEL/SQL → **文件级解压**（**默认自动**：未指定时按后缀 `.zst`/`.snz` 推断，显式值优先，`--compress none` 强制按明文读并覆盖后缀；截断/损坏的帧在读数据时报 `unexpected EOF` 等错误）；Parquet → **接受但忽略**（页 codec 写在 footer 里由读端自动解码，配置记录标 `ignored: Parquet codec from footer`）。配置记录里 `auto` 表示按后缀推断 | 自动（按后缀） |
| `--mode` | `-M` | 导入模式 | `insert` |
| `--table` | `-t` | 目标表名（`insert`/`replace`/`insert_update` 三种模式均必填；`--mode create` 已移除，不再有"省略则取 SQL 文件建表语句表名"的分支） | 无 |
| `--columns` | `-c` | 列映射（见下方说明） | 空 |
| `--messages` | `-m` | 把全部日志记录**追加**到该文件，终端不再打印（文件内容就是命令行日志本身；已存在的内容保留） | 空 |
| `--progress-interval` | | 定时进度日志的间隔（必须 > 0 且 ≥ 100ms，否则用法错误退出码 2） | `5s` |
| `--threads` | | 并行导入任务数（1=不并行；上限 256）。worker 数 + 1 超过服务端 `@@max_connections`、或 `--threads` 让重放缓冲总量（每 worker 一份，下限 8 MiB）超过进程预算时，在任何数据移动之前各记一条 `warn` | `1` |
| `--batch-size` | | 读→写交接每批的行数（单线程与并行导入均生效；实际还受字节上限与占位符上限约束，见下） | `1000` |
| `--pipeline-buffer` | | 读→写交接队列深度（批数；0=同步交接），**按给定值执行**。该队列由全部 worker 共享，深度与 `--threads` 是两件正交的事（深度是驻留内存，线程是并发）。深度 × 单批字节预算可能超过 1 GiB 时不改写深度，只在数据移动前记一条 `warn` 报出这个价（`requested`/`batch_bytes`/`queued_bytes`/`envelope_bytes`/`hint`） | `10` |
| `--statement-size` | | 单条 INSERT 语句的字节上限，只能**压低**下面「导入攒批的硬上限与可选压低」里由 `max_allowed_packet` 导出的预算，不能抬高；`0`=不额外压低。默认预算还受驱动侧 64 MiB 客户端插值上限钳制——只有服务端报出**大于** 67,108,864 B（64 MiB）的包时才轮到它——实测 67,108,864 时 `batch_bytes=60397977 limiting_factor=max_allowed_packet`，67,109,888 时同一数字改记 `limiting_factor=driver_packet_cap`，测试床按 OceanBase V4.x 默认的 `max_allowed_packet=16M` 时决定者是 `max_allowed_packet`（`batch_bytes=15099494`）。单行大于该预算时仍独立成批（一行无法再拆分） | `0` |
| `--default-charset` | | 连接与输入文件字符集，须与导出时一致（见导出侧说明） | `utf8mb4` |

**`--columns` 列映射说明：**

支持两种格式：
- **位置映射**：`--columns "name,age,email"` - 文件列按位置映射到表列，条目数必须等于文件列数
- **名称映射**：`--columns "user_name=name,user_age=age"` - 按列名指定文件列到表列的映射，**只要求写出来的映射有效**：可以只写文件中的部分列（其余字段不导入），书写顺序不影响结果

通过检测 `=` 符号自动识别格式。名称映射写出的每一条都在读取数据前校验：文件列必须存在于文件的列名行（大小写不敏感）、同一文件列不得写两次、同一目标列不得被两列写入；未写进映射的文件列不导入（启动时记一条 `unmapped file columns are not imported`），未写进映射的目标列取 DEFAULT/NULL/自增值。

**导入模式：**

| 模式 | 说明 |
|------|------|
| `insert` | 追加数据到表 |
| `insert_update` | 插入新行或更新主键匹配的行 |
| `replace` | 删除表所有数据后**普通 INSERT**（不是 MySQL 的 `REPLACE INTO`） |

> 历史上的 `--mode create`（建表后导入）已从三个引擎整体移除——imex 导入不重放 DDL。给出 `--mode create` 在校验阶段（建连之前）即 `invalid --mode "create": must be one of insert/insert_update/replace`、退出 2。SQL 文件里的 `CREATE TABLE` 会被读取器跳过、只导 `INSERT`；要建表先用 `imex show tab` 取 DDL、用标准客户端执行，再以 `--mode insert` 导入。

> `replace` 是**全量替换**，不是按唯一键逐行覆盖：先 `SET FOREIGN_KEY_CHECKS=0`，再用一条 `DELETE FROM <表>` 清空目标表，随后数据行仍按普通的 `INSERT INTO … VALUES (…),(…)` 写入。与 MySQL 的 `REPLACE INTO` 有三处实质差别：① 文件里没有的行会被删掉（`REPLACE INTO` 只替换键冲突的行、其余保留）；② 文件内主键/唯一键重复时第二条仍然报 `1062`（`REPLACE INTO` 会静默删旧行再插入、最后一条生效）；③ 那条 `DELETE` 是自动提交的单条语句、不在导入事务里，因此**它之后的任何失败（列超长、断连等）都会留下一个空表**，需要重跑。需要"按键覆盖、不动其它行"时用 `--mode insert_update`。清空用 `DELETE` 而不是 `TRUNCATE`，是因为后者隐式提交、不能回滚，且表被外键引用时可能直接失败。

**DEL 格式修饰选项（仅 `--format del` 生效，与 `--format sql`/`parquet` 组合时显式报错，退出码 2）：**

| 选项 | 说明 | 默认值 |
|------|------|--------|
| `--char-del` | 字符串定界符；**空值**（`--char-del ''`）表示不使用定界符，字段裸写（旧的 `--no-char-del` 已合并进来） | `"` |
| `--col-del` | 列分隔符 | `,` |
| `--row-del` | 行分隔符 | `\n` |
| `--escape` | 转义符；**空值**（`--escape ''`）表示不转义，文件里的值原样读入（旧的 `--no-escape` 已合并进来） | `"` |
| `--timestamp-fmt` | 时间戳格式（导入时按目标列类型回转换） | `yyyy-MM-dd HH:mm:ss` |
| `--date-fmt` | 日期格式（导入时按目标列类型回转换） | `yyyy-MM-dd` |
| `--skip-count` | 跳过前 n 行数据（列名行单独读取，不计入） | `0` |
| `--row-count` | 最多导入 n 行 | `0`（无限制） |
| `--commit-count` | 每 n 行提交一次事务 | `1000` |
| `--header` | 输入文件第一行不是列名。无表头时必须同时用 `-c/--columns` 指定目标列，否则报清晰错误；反过来，只给 `-c` 而不给 `--header=off` 时第一行仍按列名行处理并被丢弃（文件本身无法区分两种情况），此时若这些字段与目标表列名全不匹配，工具会发出 `the first record of the input file was treated as the column header and not imported` 的 WARN 日志（`--messages` 打开时同样进该文件），提示补上 `--header=off` | `on` |

**全局选项：**

| 选项 | 说明 | 默认值 |
|------|------|--------|
| `--log-level` | 日志级别（debug/info/warn/error） | `info` |
| `--log-format` | 日志布局 `console`/`text`（亦 `IMEX_LOG_FORMAT`）；与 `--log-level` 同层同处 | `console` |
| `--error-stack` | 失败时打印完整调用堆栈（可用 `IMEX_ERROR_STACK=1`） | `false` |
| `--echo-sql-values` | 失败 SQL 回显与 `db interaction` 交互日志内联真实数据值（默认脱敏，可用 `IMEX_ECHO_SQL_VALUES=1`；开启后真实值进入 stderr 与 `--messages` 文件） | `false` |
| `--no-sql-tag` | 不在工具主动执行的语句前加 `/* imex:<commit> */` 归因注释（默认加，可用 `IMEX_NO_SQL_TAG=1`） | `false` |

### list - 元数据查询

```bash
imex list <object|缩写> [连接选项] [查询选项]
```

`list` 读取 `information_schema`。结果、日志、错误各走自己该走的通道（见下表与「输出通道」段），因此可以直接接管道。连接选项与 export 相同（含必输的 `--engine` 与六个 `IMEX_*` 连接变量，见「连接信息来自环境变量」，`--engine` 由 `-E` 或 `IMEX_ENGINE` 给出），但 `--database` 对大多数对象**不是必填**；`--password` 始终必填（缺失时提示 `--password is required (or set IMEX_PASSWORD)` 并退出码 `2`），`--host` 与 `--user` 同样走内置默认值。`--engine pg` 时九个对象里八个可用，`evt`（事件）退出 `2`；`-D` 是连接的库，对象范围取 `current_schema()`，系统 schema（`pg_catalog`、`information_schema`、`pg_toast`）默认排除，`--all` 取消排除。`--engine dm` 时八个对象可用（除 `events` 外全部：`databases`、`schemas`、`tables`、`views`、`columns`、`indexes`、`triggers`、`procedures`、`functions`），`events` 退出 `2`；`-D` 对 tables/views/triggers/procedures/functions/columns/indexes 是模式名（进 DSN 并过滤 `OWNER`），对 `databases` 过滤库名、对 `schemas` 过滤模式名且都不进 DSN；五个系统模式在 `schemas`、`tables`、`views`、`triggers`、`procedures`、`functions` 上默认排除，`--all` 取消排除（见「达梦引擎」）。子命令以英文全名为规范名、3–4 字母短名为等价别名（`imex list tables` 与 `imex list tab` 解析到同一子命令，与 `show`/`compare` 同形；下表用全名列举对象）：

| 对象 | 需要的范围 | 输出列 |
|------|------------|--------|
| `databases` | 无；`-D` 只把结果缩小到该库 | `database charset collation` |
| `tables` | 无；`-D` 限定库，`--type base\|view\|all` 选类型 | `database table type engine rows data_length index_length comment` |
| `views` | 无；`-D` 限定库 | `database view check_option is_updatable definer security_type` |
| `columns` | **必须** `-D` 且 `-t` | `database table column ordinal type nullable default key extra comment charset collation`（MSSQL 为 `database table column ordinal type nullable identity computed charset collation`） |
| `indexes` | **必须** `-D` 且 `-t` | `database table index non_unique seq column cardinality index_type` |
| `triggers` | 无；`-D` 限定库，`-t` 只列该表的触发器 | `database trigger event table timing statement definer` |
| `procedures` | 无 | `database routine type definer security deterministic data_access` |
| `functions` | 无 | `database routine type definer security deterministic data_access` |
| `events` | 无；`-D` 限定库 | `database event status execute_at interval_value interval_field definer last_executed` |

不给 `-D` 时，除 `databases` 外的对象只列非系统库（`information_schema`/`mysql`/`performance_schema`/`sys`），`--all` 把它们也纳入；显式给了 `-D mysql` 则照常只列 `mysql`。`--pattern` 对名称列做 `LIKE` 匹配，`%`、`_` 为通配符，反斜杠转义，例如 `--pattern 'tmp\_%'`。

`list columns` 的末两列是 `charset` 与 `collation`，各引擎口径不同：MySQL/MariaDB 取列级 `CHARACTER_SET_NAME`/`COLLATION_NAME`；PG/GaussDB 的列没有独立字符集，`charset` 显示所在库的 encoding（库级），`collation` 取列级 `collation_name`；SQL Server 字符集隐含在排序规则中，`charset` 为空占位、`collation` 取列级 `collation_name`；达梦的目录不暴露这两项，均为空占位。非字符类型的 `collation` 为空串而非字面 `NULL`。这些是**只读展示**；其中列级字符集/排序规则与表级 `charset`/`collation` 均由 `compare` 参与比较（详见「compare - 结构比较」一节的比较口径）。

对象名支持3–4 字母的固定简写，大小写敏感（`imex list <简写> --help` 与全名完全等价）：

| 对象 | 简写 |
|------|------|
| `databases` | `dbs` |
| `tables` | `tab` |
| `views` | —（无简称，用全名） |
| `columns` | `col` |
| `indexes` | `idx` |
| `triggers` | `trg` |
| `procedures` | `proc` |
| `functions` | `func` |
| `events` | `evt` |

**输出选项：**

| 选项 | 说明 | 默认值 |
|------|------|--------|
| `--header` | `off` 不打印表头行 | `on` |
| `--pattern` | 名称列 `LIKE` 过滤 | 空 |
| `--all` | 不给 `-D` 时也包含系统库 | `false` |
| `--type` | `tables` 选 `base`/`view`/`all` | `base` |
| `--table` | `-t`，`columns`/`indexes` 必填，`triggers` 用作过滤 | 空 |
| `--output` | `-o`，把结果写入该文件（覆盖已存在的同名文件） | 空 |
| `--no-overwrite` | 配合 `--output`：目标已存在则拒绝并退出码 `1`，不改写 `--messages` 文件 | `false` |
| `--messages` | `-m`，把日志与错误**追加**写入该文件、屏幕完全安静；**结果不受它影响**，仍去 `stdout` 或 `--output` | 空 |

**输出通道**（`list`、`show`、`exec` 共用同一张表）：

| `--output` | `--messages` | 结果 | 日志与错误 |
|------------|--------------|------|------------|
| 有 | 无 | 该文件 | stderr |
| 有 | 有 | 该文件 | `--messages` 文件，屏幕安静 |
| 无 | 无 | stdout | stderr |
| 无 | 有 | **stdout**（不受 `--messages` 影响） | `--messages` 文件，屏幕安静 |

`--messages` 只接管日志与错误，**从不接收结果**；要把结果落成文件必须显式给 `--output`。两者指向同一个路径是用法错误，退出码 `2`（结果按覆盖写、日志按追加写，同一个文件无法两者兼得）。结果先缓冲、成功结束后才投递，因此失败的运行不会在文件里留下半截结果。缓冲的上限由命令输出规模决定：本机实测最大的一次普通运行（全服务器 `list tables`）为 12,848 字节 / 141 行（2026-11-02 复测，行数随服务器上的表数变化；同一命令在设计轮为 12,747 字节 / 140 行）。

`table` 是唯一的输出格式：缓冲全部行后按 rune 宽度对齐，列间两个空格，NULL 输出大写 `NULL`（与字面字符串 `NULL` 无法区分），值里的反斜杠、制表符、回车、换行转成 `\\`、`\t`、`\r`、`\n`。空结果不算错误：退出码 0，仍打印表头。

```bash
imex list databases -u root -p pass
imex list schemas -u root -p pass
imex list sche -u root -p pass -D shop
imex list dbs -u root -p pass -D shop
imex list tab -u root -p pass -D shop
imex list columns -u root -p pass -D shop -t orders
imex list indexes -u root -p pass -D shop -t orders
imex list procedures -u root -p pass --pattern 'etl\_%'
imex list tab -u root -p pass -D shop -o /backup/shop_tables.txt
```

用法错误（未知对象、缺少 `-D`/`-t`、非法 `--type`、`--output` 与 `--messages` 同路径）退出码 2，错误文本在 stderr；连接或查询失败、`--no-overwrite` 命中已存在文件退出码 1。

### show - 对象定义导出

```bash
imex show <kind> <对象名> [连接选项] [-D 库名] [-o 文件]
```

`show` 打印**一个**对象在服务器上保存的定义，与 `list` 的「枚举一批」分工互补：批处理由 `list` 出名字，逐个取定义交给 `show`。表的建表语句也只在这里取得——`export -f sql` 的产物是纯数据，全工具取建表文本的地方只有 `show tab`。七个 kind 一律全名规范名 + 短名简称。每个引擎都取，只是取法不同：MySQL 走 `SHOW CREATE` 语句族；PostgreSQL 没有 `SHOW CREATE`，定义由系统目录重建（列、类型、默认值、约束经 `format_type`/`pg_get_constraintdef` 拼回，视图/函数/存储过程/触发器经 `pg_get_viewdef`/`pg_get_functiondef`/`pg_get_triggerdef`，模式拼成 `CREATE SCHEMA … AUTHORIZATION …;`）；达梦走 Oracle 模式的 `DBMS_METADATA.GET_DDL`，模式这一层取 `GET_DDL('USER',…)`——达梦的模式与账号是同一个对象，`GET_DDL('SCHEMA',…)` 会报 `-20001`，所以输出是 `CREATE USER … IDENTIFIED BY <PASSWORD> …`，口令由服务端元数据层脱敏成占位符。`evt`（事件）只有 MySQL 有——`--engine pg`、`--engine dm` 与 `--engine gauss` 下 `show evt` 在建库连接之前退出 `2`。Gauss 的取法又不同：`show tab` 走服务端原生 `pg_get_tabledef(regclass)`，其余 kind 没有等价的定义函数，同样在连库前退出 `2`（见「GaussDB / openGauss 引擎」）。`schema` 是唯一不带 schema 限定的 kind：模式名本身就是完整引用，`imex show schema appdb` 不需要 `-D`。下表是 MySQL 一侧的语句与结果列（`internal/backend/show_mysql.go`）：

| 规范名（全名） | 简称 | 语句 | 定义所在列 |
|------|------------------|------|------------|
| `schema` | `sche` | `SHOW CREATE DATABASE` | `Create Database` |
| `table` | `tab` | `SHOW CREATE TABLE` | `Create Table` |
| `view` | —（无简称） | `SHOW CREATE VIEW` | `Create View` |
| `trigger` | `trg` | `SHOW CREATE TRIGGER` | `SQL Original Statement` |
| `event` | `evt` | `SHOW CREATE EVENT` | `Create Event` |
| `procedure` | `proc` | `SHOW CREATE PROCEDURE` | `Create Procedure` |
| `function` | `func` | `SHOW CREATE FUNCTION` | `Create Function` |

短名与全名等价（`imex show table x` 与 `imex show tab x` 逐字节相同），大小写敏感。MySQL 里 schema 就是 database，所以 `show schema` 读的是 `SHOW CREATE DATABASE`；PostgreSQL 与达梦的 schema 在 database 里面，重建/取定义的方式见上一段。上表的「语句」与「定义所在列」两列是 MySQL 一侧的方言数据（`internal/backend/show_mysql.go`，经 `Backend.ShowDefinition` 取得）；pg 侧由 `internal/backend/show_postgres.go` 交回目录重建查询、达梦侧由 `internal/backend/show_dameng.go` 交回 `DBMS_METADATA.GET_DDL` 调用，各引擎取不到定义的那个 kind（pg/dm 的 `evt`）在建连前被 `Refusals(CmdShow)` 拒掉，不会拨号。每个查询都只回一行一列，`show` 按列名取值、取不到时退化为「第一个以 `CREATE` 开头的值」，绝不把 `sql_mode` 或 `time_zone` 当定义输出。MySQL 的 `SHOW CREATE` 不返回终止符，工具补一个 `;\n`；自带结尾 `;` 的形态（Gauss/达梦 `GET_DDL` 的表与 PL/SQL、pg 的目录重建表）按 `hasTerminator` 回报，不再追加，避免出现 `;;`。

`information_schema` 被刻意排除：`TRIGGERS.ACTION_STATEMENT` 只有函数体没有触发器头，`ROUTINES.ROUTINE_DEFINITION` 丢参数列表与 `RETURNS`，`VIEWS.VIEW_DEFINITION` 是解析后的规范化文本——都不足以重建对象。

对象名可以自带库限定（`mydb.users`、`` `mydb`.`users` ``），此时不需要 `-D`；否则必须给 `-D`，两者都没有是用法错误退出码 `2`。引号内的双写反引号是转义，所以 `` `a.b`.`c` `` 只在第二个点处切分。输出通道与 `list` 完全同一张表（含 `--output`/`--no-overwrite`/`--messages` 与同路径拒绝）。

`show` 与其它四个命令一样接受 `--header=on/off`（默认 `on`，非法值退出码 2），但它写的是单条 CREATE 定义文本而不是表格，没有表头行，因此取值只做校验、不改变产物；旧的 `--no-col-names` 已删除且不留别名。

`show` 另有 **`--sql-dialect`**（`auto`/`mysql`/`pg`/`dm`，默认 `auto`，无简写，与其余四个命令同一个枚举、同一句非法值文案 `invalid --sql-dialect "oracle": must be one of auto/mysql/pg/dm` 退出 2）。七个 kind 都接受它，因为它是注册在 kind 上的同一个选项；`auto` 就是上面那一套「逐字节抄回服务器文本」。给出与所连引擎原生语法不同的取值时，目前只有 **`--engine dm` ＋ `mysql`** 这一对有实现，且 `tab`（表，按系统目录重建）与 `vws`（视图，受控改写 SELECT 体）两种 kind 都能转换——定义不再抄服务器，而由系统目录重建（`internal/ddl`，设计与取证见「跨语法定义输出」一节）。其余两种情形在**连库之前**退出 `2`，并且各自说明缺的是哪一格：kind 不是 `tab`/`vws`（即 `trg`/`prc`/`fcn`/`sch`/`evt`）→ `--sql-dialect mysql cannot convert show <kind>: <按 kind 给出的具体原因>`（如触发器的 PL/SQL 体、例程的声明与控制流、被遮蔽的 schema 口令、达梦根本没有的事件）；pair 不是 dm→mysql → `--engine dm to --sql-dialect pg is not a conversion this build makes: only dm to mysql rebuilds a table or view definition`。同一个选项名在这里是第三种含义：`export`/`import` 那里它选 `-f sql` 产物的语法，这里它选定义打印成的语法。

```bash
imex show tab users -D mydb                     # 打到 stdout
imex show view v_orders -D mydb -o /backup/v_orders.sql
imex show proc build_etl -D mydb -o /backup/etl.sql
imex show tab mydb.users                        # 名字自带库，不需要 -D
imex show tab t_order -E dm -D APP --sql-dialect mysql   # 达梦的表、MySQL 的语法
imex list tab -D mydb --header=off | awk '{print $2}' | while read -r t; do
  imex show tab "$t" -D mydb -o "/backup/ddl/$t.sql" -m /backup/ddl/run.log
done
```

对象定义（DDL）的回放不走 `imex import`——`import` 只重放 `INSERT`，把 `CREATE TABLE` 与一切其它语句一律跳过。`show` 存的建表文本请交给下一节的 `imex exec`：它按顶层 `;` 逐条执行任意 SQL，`imex show tab users -D mydb \| imex exec -D otherdb` 就把建表语句原样重放到另一张库里（自 `v0.28.0`，见「exec - 纯执行 SQL」一节）。

### exec - 纯执行 SQL

自 `v0.28.0`。`exec` 把任意 SQL 直接发往目标并回报每条做了什么，独立于 `export`/`import` 的数据导入导出路径——`show` 存的建表文本、临时的一条 `ALTER`、一段脚本，都从这里执行。

```bash
imex exec [连接选项] [-D 库名] [-f 文件 | '单条 SQL']     # 不给 SQL 时从标准输入读
```

SQL 来源三选一，互斥：位置参数给一条、`-f` 指定脚本、或从 stdin 读（`show` 产物直接管道进来）。文本按**引擎语法**在顶层 `;` 处切分，逐条执行、遇到第一条被服务端拒绝的即停：返回值语句打成 `list` 同款对齐表，写入语句报 `OK`／`N rows affected`／`last_insert_id`。

| 选项 | 作用 |
|------|------|
| `-f, --file` | 从该文件读 SQL（与位置参数、stdin 互斥） |
| `-D, --database` | 语句运行的默认库（亦 `IMEX_DATABASE`） |
| `--engine` | `mysql`／`pg`／`dm`／`gauss`／`mssql`，决定顶层 `;` 的切分规则 |
| `--header` | `off` 令结果集不打表头行 | `on` |
| `-o`/`-m`/`--no-overwrite` | 与 `list`/`show` 完全同一套输出通道 |

```bash
imex exec -D mydb 'CREATE TABLE t (id INT PRIMARY KEY, name TEXT)'   # 内联一条
imex exec -D mydb -f schema.sql                                       # 跑一份脚本
imex show tab users -D mydb | imex exec -D otherdb                    # 重放 show 存的 DDL
```

例程定义体内自带 `;` 者须用带 `DELIMITER` 指令的脚本经 `-f` 执行——体内裸 `;` 会被读成语句结束。完整帮助见 `imex exec --help`，逐字节契约见 `docs/cli-oracle.txt` 的 `## exec` 段；设计与取证见需求文档 2.7。

### compare - 两表/对象比较（table 结构 / data 摘要 / 定义文本）

自 `v0.53.0`，自本版起拆为**纯父命令**：`compare` 本身不再直接比较、也不连库，裸调用只给出用法提示（exit 2）；每种比较各自是一个子命令，必须显式选择：

- **`compare table`**（简称 **`tab`**）读取两个表的系统目录元数据，比较**表级属性（字符集/排序规则/注释）、字段、键与索引**的结构差异。
- **`compare data`** 全表扫描两表，比较**规范编码、顺序无关的数据摘要**。
- **`compare <kind>`**（`schema`/`view`/`trigger`/`event`/`procedure`/`function`，简称分别为 `sche`／无／`trg`／`evt`／`proc`／`func`）比较同名对象的 **DDL 定义文本**：两侧各自经 `show` 原样读取 `SHOW CREATE`，再逐行归一化后按行号对齐比对。

两侧可在同库、不同库或不同引擎（五引擎任意组合）。整个命令族简称 **`cmp`**（与 `export`/`exp`、`import`/`imp` 同形，`imex cmp table ...` 与 `imex compare table ...` 完全等价）。v0.77.0 曾把结构子命令命名为 `object`（别名 `obj`），现已改名为 `table`/`tab`；`object`/`obj` 兼容别名已删除、不再解析，帮助与文档以 `table`/`tab` 为准：

```bash
imex compare table -E mysql -h 127.0.0.1 -D db1 -t users \
  --to-engine pg --to-host 127.0.0.1 --to-port 5432 \
  --to-user u --to-password pw --to-database db2 --to-table users
imex compare data -E mysql -D db1 -t users --to-engine pg --to-database db2 --to-table users
```

左表沿用全套连接选项（`-E/-h/-P/-u/-p/-D` 与 `IMEX_*`），以 `-t/--table` 指表；右表用对称的 `--to-*` 选项，并可改由专属环境变量 `IMEX_TO_ENGINE/HOST/PORT/USER/PASSWORD/DATABASE/TABLE` 提供（**不继承**左侧的 `IMEX_*`，两套变量互不串台，跨引擎比较必须拨向两个独立端点）。优先级与左表一致：**显式 flag > 环境变量 > 默认值**。两侧引擎/主机/端口/库全同时共用一次连接。

| 选项 | 环境变量 | 作用 |
|------|----------|------|
| `-t, --table` | — | 左表名（必填） |
| `--to-engine/--to-host/--to-port/--to-user/--to-password/--to-database/--to-table` | `IMEX_TO_ENGINE/HOST/PORT/USER/PASSWORD/DATABASE/TABLE` | 右侧连接与表名（除 host/port/user 有默认值外均必填） |
| `-o`/`--no-overwrite` | — | 报告写文件（默认 stdout） |
| `-m/--messages` | — | 只接日志与错误，不接报告 |
| `--fail-on-diff` | — | 有真实 `diff` 时退出 3（`word` 不触发），供 CI 卡结构漂移 |
| `--show-same` | — | 报告也列出匹配项（默认只列差异）；只改展示，不影响摘要计数与 `--fail-on-diff` |
| `--ignore-columns` | — | 按列名跳过整列（大小写不敏感，逗号分隔或可重复） |
| `--ignore-attrs` | — | 按属性名跨对象跳过：`charset,collation,comment,default,extra,key,name,nullable,type`；未知名字报用法错误 |

上表整体适用于 `compare table`；`compare data` 只接受其中的连接/`-t`/`--to-*`/`-o`/`-m`/`--fail-on-diff`/`--show-same`/`--ignore-columns`，不含 `--header`/`--ignore-attrs`。

`--to-port` 与 `IMEX_TO_PORT` 都支持逗号分隔的多地址形式（如 `5432,5433` 配 `IMEX_TO_HOST=h1,h2`）；仅当两者都未指定时，端口才取右引擎的默认值。生效的环境变量名会记入日志（`connection values supplied by environment`），与左表同款，且只记名字不记值。

**比较口径**：先比表级的 `charset`、`collation`、`comment`，再按列名（大小写不敏感）配对比列；类型按「族＋子类型＋声明宽度」严格比较，长度/精度/标度不同即 `diff`。表级属性各引擎目录口径不一（如 MySQL 的表级 `utf8mb4` 对 PG 的库级 `UTF8`、有的引擎不暴露表注释），因此**表级属性只要有一侧为空或两侧跨引擎，就降为 `word`，不触发 `--fail-on-diff`**；只有同一引擎上两个非空值不同（如把表排序规则从 `utf8mb4_bin` 改成 `utf8mb4_general_ci`）才是真实 `diff`。差异分三级：`diff` 是真实结构差异，`word` 是同一概念在不同引擎的拼写/命名差异（MySQL `INT` 对 PG `integer`、`PRIMARY` 对 `<表>_pkey`）或上述表级口径差异，严格契约下两者都算差异。索引按「唯一性＋有序键列」的签名配对，不因引擎命名约定不同而误报。表不存在时报 exit 1（与 `show`/`list` 一致）。

例：同构跨引擎表报 `N same, M word, 0 diff`，真实差异表逐项列出 `LEVEL/OBJECT/NAME/ATTRIBUTE/LEFT vs RIGHT`；加 `--show-same` 后匹配项也以 `SAME` 行列出（`DIFF`/`WORD` 在前、`SAME` 在后），便于逐字段审计——该开关只改展示，摘要计数与 `--fail-on-diff` 判定完全不变。已知无害的差异可用 `--ignore-columns` / `--ignore-attrs` 跳过：被跳过的字段从报告与计数中一并移除（因此也不会触发 `--fail-on-diff`），未知属性名报 exit 2，生效的忽略清单会以 WARN 记入日志，避免 CI 门禁被静默削弱。

**`compare data`** 的两侧各自全表扫描，按列名（大小写不敏感）配对共有列、按类型族做规范编码（整数/小数/浮点/布尔/文本/二进制/时间；`NULL` 与空串区分），逐行哈希后以可交换累加器汇总，因此**不需要主键、`ORDER BY` 或依赖引擎排序规则**，跨引擎同一批数据得到相同摘要。报告打印两侧的 `行数 + 摘要` 与 `MATCH`/`DIFFER` 判定；行数不同直接判差异。`--ignore-columns` 同时从摘要中剔除相应列；数据不同或行数不同都计入 `--fail-on-diff`（exit 3）。这是全量精确比较、无采样，代价是双侧各一次全表读，且非同一快照的活跃写入表可能出现假差异。

**八个子命令**：裸 `compare`（含 `cmp`）已是纯父命令——不带子命令时只报用法提示（exit 2），不连任何数据库；比较能力全在八个子命令里，连接/env/密码/目录读取语义与旧版裸命令一致，只是入口从"一个命令加开关"变成"明确的子命令"。

```bash
imex compare tab -E mysql -D db1 -t users --to-engine pg --to-database db2 --to-table users   # tab = table，只比结构
imex compare data -E mysql -D db1 -t users --to-engine pg --to-database db2 --to-table users  # 只比数据摘要
imex compare view -E mysql -D db1 -t myview --to-engine pg --to-database db2 --to-table myview  # 只比视图定义文本
imex cmp tab ...        # cmp 别名下同样可用
```

| 子命令 | 别名 | 报告内容 | `--fail-on-diff` 依据 |
|--------|------|----------|------------------------|
| `compare table` | `tab` | 仅表级属性/列/键/索引的结构差异 | 结构 `diff` |
| `compare data` | — | 仅全表数据摘要段，独立给出 `MATCH`/`DIFFER` 判定 | 摘要不等或行数不同 |
| `compare schema`/`view`/`trigger`/`event`/`procedure`/`function` | `sche`／无／`trg`／`evt`／`proc`／`func` | 对应对象的 DDL 定义文本，归一化后逐行对齐比对 | 归一化后定义不同 |

flag 按用途收窄，且**全部挂在子命令上**（父命令没有任何比较 flag）：`data` 只保留连接、`--table`/`--to-*`、`--ignore-columns`（用于挑选参与摘要的列）、`--fail-on-diff`、`--show-same` 与输出选项；定义比对子命令同样只有连接/`--table`/`--to-*`/`--fail-on-diff`/`--show-same`/输出选项，**不带** `--ignore-columns`/`--header`/`--ignore-attrs`（DDL 定义没有列、表头或属性概念）——越界的 flag 直接报 unknown flag，不做静默忽略。旧的 `--data` 开关已整体移除。

**定义比对口径**：`table` 有 typed 目录结构可做跨引擎语义级比对，定义比对的子命令没有——view/procedure/function/trigger/event/schema 只有服务器返回的 DDL 文本。两侧各自经与 `show <kind>` 完全相同的路径原样读取定义（`SHOW CREATE ...`，不解析成结构），再逐行归一化：**每行去首尾空白、行内连续空白折叠为一个空格、去掉行尾分号、丢弃整行 SQL 注释、整体转小写**，然后按行号对齐，逐行判 `Same`/`Diff`；一侧缺行记为 `(absent)` 的 `Diff`。默认只列差异行，`--show-same` 连匹配行一起列，摘要计数与 `--fail-on-diff` 判定不受展示开关影响。这是**文本级等价**而非语义解析：字符串字面量的大小写也会被折叠，故主要面向**同引擎/同方言**的两侧（同结构跨引擎因语法措辞不同会判 `Diff`，属预期）。某引擎不支持的对象（如 Gauss 仅支持 table、PG/DM 无 event、MSSQL 全不支持）在拨号后按 `show` 的同一拒绝规则报用法错误。各子命令的 `--help` 正文见 `docs/cli-oracle.txt` 的 `## compare` 各段。

### sqlfuzz - MyBatis 随机 SQL 双库比对

自 v0.76.0。`sqlfuzz` 解析一份 MyBatis mapper XML，从其中的 `<select>` 动态 SQL 骨架**随机生成** SELECT 语句，把每条生成的 SQL 分别发往两个库执行，再**逐行有序**比对两侧结果并报告各自耗时。用途是给"同结构迁移前后"或"跨引擎等价实现"做模糊回归：同一批随机 SQL 形态在两库上应得到相同结果。

从 v0.76.0 起，`sqlfuzz` 按 **Unix 管道**拆成三个独立子命令，每段是一个文件到文件的过滤器，可单独审查、替换或重跑：

```bash
# 1) gen：解析 XML + 采样，每个 <select id> 生成一批 SQL 文件 + manifest
imex sqlfuzz gen --xml UserMapper.xml --out-dir ./fuzzsql \
  -E mysql -h 127.0.0.1 -D db1 -u root -p pw \
  --sample-table users --iterations-per-id 10 --seed 42

# 2) run：同一批 SQL 分别打两个库，各出一份 JSONL 报告（平均耗时在此统计）
imex sqlfuzz run --sql-dir ./fuzzsql --report ./left.jsonl \
  -E mysql -h dbA -D db1 -u root -p pw --repeat 5 --warmup 1
imex sqlfuzz run --sql-dir ./fuzzsql --report ./right.jsonl \
  -E pg -h dbB -D db2 -u u -p pw --repeat 5 --warmup 1

# 3) cmp：比对两份报告，逐行有序分析差异
imex sqlfuzz cmp --left-report ./left.jsonl --right-report ./right.jsonl \
  --show-same --fail-on-diff
```

三段工件都是**纯文本**：SQL 文件是 `<select id>.<序号>.sql`（一文件一 SQL）；`manifest.jsonl` 每行记 `{id, seq, file, seed, sql_sha256}` 作跨阶段对齐键；报告是 JSONL，每行一条 case，含状态、耗时统计（`avg/min/median/max/p95` 毫秒）和规范化结果行。固定 `--seed` 时 `gen` 的整目录字节可复现；`--sample-file` 可让生成完全离线（配合 `--dump-sample` 落盘采样快照）。`run` 只连一个库——要对 N 个库比对就跑 N 次；每条 SQL 先 `--warmup` 次预热再 `--repeat` 次计时。`--digest-only` 只存结果摘要（紧凑，但只能判同不同，无法定位首个差异单元格）。

**分层采样**：默认仍是 `SELECT * FROM <table> LIMIT n` 的头部采样，行为不变。给 `sqlfuzz sample/samp` 或在线 `sqlfuzz gen` 加 `--stratify-by account_id` 后，会先取该列的不同非 NULL 值（最多 `--stratify-groups` 个，默认 16），再对每个分层各取 `--sample-rows` 行。这样即使大账号有海量数据、小账号只有一行，小账号的值也会进入采样池并出现在生成的 SQL 中；多列分层彼此独立，`NULL` 不作为分层。`--stratify-by` 与 `gen --sample-file` 互斥，因为离线快照已经携带最终值池。典型用法：

```bash
imex sqlfuzz sample --sample-table orders --stratify-by account_id \
  --stratify-groups 8 --sample-rows 20 \
  -E mysql -h 127.0.0.1 -D db1 -u root -p pw -o ./sample.json
```

**MyBatis 动态标签是开关而非 OGNL 求值**：`<if>` 决定取舍、`<choose>` 选一个分支、`<foreach>` 生成 1～5 个元素、`<include>` 展开 `<sql>` 片段；`#{...}` 绑定一个从采样真实数据取到的值（按列类型族决定是否加引号），`${...}` 替换为真实列名或 `ASC/DESC` 安全候选。只处理 `<select>` 语句体，`<insert>/<update>/<delete>` 忽略。`--dedup` 可去掉同一 id 内重复的 SQL 形态。

**形态探索模式 `--gen-mode`**：`random`（默认）按 seed 从 RNG 为每个 id 抽 `--iterations-per-id` 个形态，输出与旧版逐字节一致；`exhaustive` 穷举所有动态分支组合（`<if>` 真假 × `<choose>` 各分支 × `<foreach>` 长度 × `ORDER BY` 方向），组合数受 `--max-shapes`（默认 10000，`0` 关闭上限）约束，超限报错并提示用 `--select-id` 缩小范围；动态 `<include refid="${...}">` 在 exhaustive 下报错（候选片段内决策点不固定），改用 random。两种模式下采样值仍走 seed 驱动的 RNG，固定 seed 均可复现。

典型用法：

```
imex sqlfuzz gen --xml UserMapper.xml --out-dir ./fuzzsql \
  -E mysql -h 127.0.0.1 -D db1 -u root -p pw \
  --gen-mode exhaustive --max-shapes 10000
```

比对是**逐行有序**的（列头大小写不敏感、数值与时间跨引擎规范化、`NULL` 与空串区分），因此行序变化也会被判为差异——这与 `compare data` 的顺序无关摘要互补。两侧都报同一个 SQL 错误视为相同，一侧成功一侧报错视为差异。`cmp` 默认 exit 0（差异只写进报告），加 `--fail-on-diff` 后有差异 exit 3，便于 CI 门禁；`--latency-ratio N` 把右侧耗时≥左侧 N 倍的语句标为性能提示（不改变 SAME/DIFF 判定）。`--perf-report <path>` 另写一份 **CSV 性能报告**到独立文件（默认关闭，可直接用 Excel 打开），每条语句一行、布尔值写「是/否」。耗时取 `sqlfuzz run` 对每条 SQL `--repeat` 次计时（先 `--warmup` 次预热不计）的墙钟毫秒统计，左右各出 **平均/最小/中值/最大** 四个维度；首行表头 `语句ID,序号,左侧平均毫秒,左侧最小毫秒,左侧中值毫秒,左侧最大毫秒,右侧平均毫秒,右侧最小毫秒,右侧中值毫秒,右侧最大毫秒,耗时比,结果相同,标记偏慢,备注`（14 列）。`耗时比`=右侧**平均**÷左侧**平均**（中值等仅作展示参照，不改变判定与阈值），`标记偏慢` 由 `--latency-ratio` 阈值标注，含逗号字段自动加引号转义。`cmp` 的终端分析输出与 CSV 报告均为中文（相同/差异/汇总/性能提示等）。性能报告只记录、不作门禁，绝不影响退出码。

**子命令参数**：

| 子命令 | 参数 | 默认 | 说明 |
|---|---|---|---|
| sample/samp | `--sample-table` / `--xml` | 至少一个 | 采样来源表（可重复）/ 从 mapper 推断表 |
| sample/samp | `--sample-rows` | `50` | 每表采样行数；分层时为每分层行数 |
| sample/samp | `--stratify-by` / `--stratify-groups` | 空 / `16` | 分层列（可重复）/ 每列最多取多少个不同值 |
| sample/samp | `--output` / `-o` | stdout | 采样快照 JSON 路径 |
| gen | `--xml` | 必填 | MyBatis mapper XML 路径（单个文件） |
| gen | `--out-dir` | 必填 | SQL 文件 + manifest 输出目录 |
| gen | `--sample-table` | 必填* | 采样来源表（可重复）；*给了 `--sample-file` 可省略 |
| gen | `--sample-file` / `--dump-sample` | 空 | 离线采样快照的读 / 写路径 |
| gen | `--sample-rows` | `50` | 每表采样行数；分层时为每分层行数 |
| gen | `--stratify-by` / `--stratify-groups` | 空 / `16` | 在线采样分层；与 `--sample-file` 互斥 |
| gen | `--iterations-per-id` | `10` | 每个 `<select id>` 生成的随机形态数（gen-mode random） |
| gen | `--gen-mode` | `random` | `random` 抽形态 / `exhaustive` 穷举所有分支组合 |
| gen | `--max-shapes` | `10000` | exhaustive 每 id 组合数上限，`0` 关闭；超限报错 |
| gen | `--seed` | `0`（当前时间） | 固定值使整目录字节可复现 |
| gen | `--select-id` | 空 | 只生成指定 id |
| gen | `--dedup` | false | 同一 id 内去重并重新编号 |
| run | `--sql-dir` / `--report` | 必填 | SQL 文件集目录 / JSONL 报告路径 |
| run | `--repeat` / `--warmup` | `5` / `1` | 计时次数 / 预热次数 |
| run | `--commit` | false | 提交 DML 事务而非回滚（DML 只执行一次、不重复；SELECT 不受影响） |
| run | `--multi-statement` | false | 按行尾分号把每个 .sql 文件切分为多条语句（手工 SQL 目录无需 XML/sample/gen） |
| run | `--digest-only` / `--fail-fast` | false | 只存摘要 / 首错即停 |
| baseline/bl | `-t` / `--to-table` | 必填 | 两库基线校验：左表 / 右表（顺序无关全表摘要，与 `compare data` 同核心） |
| baseline/bl | `--fail-on-diff` / `--ignore-columns` | false / 空 | 基线不一致 exit 3 / 摘要时剔除易变列 |
| baseline/bl | `-E/-h/-P/-D/-u/-p` + `--to-*` | 必填 | 左库 DSN + 右库 DSN（同 `compare data`） |
| cmp | `--left-report` / `--right-report` | 必填 | 两份 run 报告 |
| cmp | `--show-same` / `--fail-on-diff` | false | 列出相同项 / 有差异 exit 3 |
| cmp | `--latency-ratio` | `0` | 相对性能阈值（0=关），右侧耗时≥左侧 N 倍 |
| cmp | `--min-abs-ms` | `0` | 绝对性能阈值（0=关），右侧平均耗时还需≥N 毫秒才标记偏慢；与 `--latency-ratio` 双条件，过滤亚毫秒抖动 |
| cmp | `--perf-report` | 空（关） | 另写 CSV 性能报告到独立文件（Excel 可直接导入，左右各出平均/最小/中值/最大毫秒 + 耗时比）；默认不输出，不影响退出码 |
| cmp | `--output` / `-o` | stdout | 差异分析报告输出文件 |
| report/rpt | `--input-dir` / `-i` | 必填 | 根目录，每个直接子目录为一个 XML 的 gen/run/cmp 产物 |
| report/rpt | `--output` / `-o` | `sqlfuzz_report.xlsx` | 统一 Excel 报表输出路径（`.xlsx`） |
| report/rpt | `--markdown` | 空（关） | 另写 Markdown 摘要 |
| report/rpt | `--title` / `--env-note` | 内置 / 空 | 报表标题 / 标题下的环境说明 |
| report/rpt | `--scene-meta` / `--method-file` | 空 | 场景标签 JSON / 环境与方法 TSV |
| report/rpt | `--json-dump` / `--no-overwrite` | 空 / false | 另存采集数据 JSON / 拒覆盖已有输出 |
| report/rpt | `--fail-on-diff` | false | 任一 XML 有差异则写完报表后 exit 3（CI 门禁，与 cmp 同语义） |

`sqlfuzz report`（别名 `rpt`）的 `--fail-on-diff` 与 cmp 同语义：报表照常写出，随后若任一案例存在至少一处差异（跨所有案例累计）则以退出码 3 结束，不加该选项时恒 exit 0；两者共用 `common.DifferencesError`，CI 门禁退出码语义完全一致。
| report/rpt | `--latency-ratio` | `0`（关） | 相对性能阈值，与 cmp 同名选项一致 |
| report/rpt | `--min-abs-ms` | `0`（关） | 绝对性能阈值，与 cmp 同名选项一致（双条件过滤亚毫秒抖动） |

`sqlfuzz report`（别名 `rpt`）是纯离线汇总器：扫描 `out/<xml名>/` 结构（含 `left.jsonl`/`right.jsonl`/`sql/*.sql`），用标准库零依赖生成 xlsx（零第三方依赖、不增大二进制），产出「总览 + 逐语句明细 + 环境与方法」三页，带表头配色、条件绿/红填充、冻结表头与自动筛选；不连库、不重跑 gen/run。相同/差异判定与逐语句耗时由两份 run 报告用与 `sqlfuzz compare` 完全相同的比对核心（`CompareReports`+`BuildPerfReport`）重新计算，**不读取 `cmp.txt`/`perf.csv`**——即使没单独跑过 compare 也能出报表，退出码列也反映真实差异。三处记账与端到端验证见需求文档与 CONTEXT。

**差异归因分类（P2）**：比对核心在 same/diff 判定之外，额外把每处差异归类为 `missing`（单侧缺失）/`one-sided-error`（一侧报错）/`status`（状态或报错信息不一致）/`row-count`（行数不同）/`column-count`（列数不同）/`header`（列名不同）/`row-order`（行序不同，行集合相同仅顺序变化）/`cell-value`（单元格值不同）/`digest`（摘要不同）之一——`EntryVerdict.DiffKind` 与 `CompareResult.DiffKinds` 聚合。`cmp` 文本输出逐条显示归因并给出汇总分布；`rpt` 总览页加 8 个「差异:*」统计列、逐语句明细页加「差异归因」列，`--json-dump` 带 `diff_kinds`。行序变化由「有序比对报差异但行集合（规范化后）相同」判定，与真正的单元格值差异区分。

**基线一致性预检（P0）**：`sqlfuzz baseline`（别名 `bl`）是连库的**阶段 0** 命令，用与 `compare data` 完全相同的顺序无关摘要核心比对两库同名表的全表数据，回答"两库是否起始数据一致"。这是升级验证的前置门禁——若基线不一致，下游所有 SQL 差异都混杂了数据漂移、不可归因于版本。它刻意做成独立命令而非 cmp/rpt 的 flag，以保持后者"纯离线文件过滤器、不连库"的契约；多表场景在脚本里对每张表循环调用即可。配合 `--fail-on-diff`，基线不一致 exit 3，可在信任任何比较结果之前阻断升级。

无子命令的 `imex sqlfuzz`（单次跑完三段、直接双库比对）保留为**已弃用**的兼容路径并给出迁移提示。完整帮助见 `imex sqlfuzz --help` 与各子命令 `--help`，设计与取证见需求文档「变更记录」与 CONTEXT 对应快照节。

### version - 版本信息

```bash
imex version
```

### encrypt - 密码加密

```bash
imex encrypt <password>
```

加密数据库密码，生成 `ENC:` 前缀的密文，可在 export/import 命令中安全使用。

**参数：**
- `password`：要加密的明文密码（必填）

**环境变量：**
- `IMEX_KEY`：加密密钥（必填，与每条密文的随机盐一起经 PBKDF2-HMAC-SHA256（600000 次迭代）派生为 32 字节 AES-256-GCM 密钥；应为高熵随机串，例如 `openssl rand -base64 32`）

**示例：**

```bash
export IMEX_KEY="my-secret-key"
imex encrypt "my-password"
# 输出: ENC:SOQZx8oP6Am7l4lmk8EShfO8pjKEW02FPd4U928cLPLFgcebkdXuaus8dgCIcRUSyQHE1okGmQ==
```

**注意：**
- 解密在 export/import 起始处自动完成（`common.ResolvePassword`），不提供公开的 decrypt 命令，以降低安全风险；`-p` 的值不是 `ENC:` 开头时按明文处理。
- 密文带随机盐与随机 nonce，同一明文 + 同一密钥每次结果都不同，不要拿密文做等值比较；`imex export`/`imex import` 每次进程只在起始处解密一次（实测带 `ENC:` 口令连本地真实库导出 2 行为 0.35–0.42 s，同命令写明文口令为 0.00 s）。
- `IMEX_KEY` 未设置或与实际密钥不符时，命令失败并退出 1，错误形如 `failed to resolve password: password is encrypted but IMEX_KEY environment variable is not set` / `failed to decrypt: wrong key or corrupted data`。
- `IMEX_KEY` 本身也是凭据，此机制只解决"密码在命令行可见"，不解决密钥托管。

## 高级用法

### 批量导出所有表

仓库不附带批量脚本（原 `scripts/export-all-tables.sh` 已于 2026-11-01 移除，见 `docs/CHANGELOG.md` 的「功能记录（v0.15.0）」）。多表场景由调用方自己循环 `imex export`，表名用 `imex list tab` 枚举——`list` 的日志与错误走 stderr，stdout 只有对齐的结果，首行是表头、第 2 列是表名：

```bash
imex list tab -D shop -u root -p pass 2>/dev/null | awk 'NR > 1 { print $2 }' |
  while read -r t; do
    imex export -D shop -u root -p pass -q "SELECT * FROM \`$t\`" \
      -o "export/shop/$t.del"
  done
```

- 换成 SQL 产物就把 `-o` 的后缀改为 `.sql` 并加 `-f sql`；建表语句另用 `imex show tab $t -o …` 取，两个文件 `cat` 起来才等价于过去带 `--create` 的单个文件；`--pattern 'order%'` 可以直接加在 `imex list tab` 上做名字过滤。
- **默认不发任何隔离级别语句**（v0.45.0 起，逐引擎语句与理由见「导出的一致性快照」段）；给出 `--snapshot-consistency` 后，每条 `imex export` 的每个连接才各开一次 `START TRANSACTION WITH CONSISTENT SNAPSHOT`，**表与表的时点不一致**（v0.14.0 的 `general_log` 取证见变更记录 112 ⑦）。要整库一致快照属于尚未实现的数据库级批量导出，见变更记录 111 之后的功能差距讨论。
- 表名或库名本身含连续空格时，`awk` 按「两个及以上空格」切列无法把它与列分隔区分——这是 `list` 对齐输出的固有性质，这类对象请改用 `--pattern` 分批或直接调用 `imex export`。
- 想把枚举结果落成文件再慢慢用：`imex list tab -D shop -o names.txt`（重跑默认覆盖，怕踩到已有文件就加 `--no-overwrite`，命中时退出 1 且原文件不动）。取每张表的建表语句用 `imex show tab`，见「show - 对象定义导出」的循环示例。

### 连接信息来自环境变量

export、import、`list`、`show` 四条需要连库的命令，六个连接选项都可以由环境变量供值，容器与 CI 里设一次即可，不必每条命令重复写地址与口令。`--engine` 也在其中，但它是**必输项**：短选项 `-E` 或环境变量 `IMEX_ENGINE` 至少给一个，都不给即以 `--engine is required` 退出 2；下面示例把六个变量全设上（含 `IMEX_ENGINE`）：

```bash
export IMEX_ENGINE=mysql IMEX_HOST=127.0.0.1 IMEX_PORT=3306 IMEX_USER=app IMEX_PASSWORD=pass IMEX_DATABASE=mydb
imex export -q "SELECT * FROM users" -o /backup/users.del   # 命令行一个连接参数都没写，全靠环境变量（含必输的 IMEX_ENGINE）
imex import -i /backup/users.del -t users
imex list tab
```

| 选项 | 环境变量 | 空白取值 | 说明 |
|------|----------|----------|------|
| `--engine` | `IMEX_ENGINE` | 按未设置（即没给这个必输项，退出 2） | 数据库引擎（必输）；短选项 `-E`，取值同 `--engine`（大小写不敏感、裁两端空白）；`-E` 与 `IMEX_ENGINE` 都不给即 `--engine is required` 退 2，非法值仍以 `invalid --engine` 退出码 `2` 拒绝 |
| `--host` | `IMEX_HOST` | 按未设置 | 主机地址；也可逗号分隔给多个 |
| `--port` | `IMEX_PORT` | 按未设置 | 端口；也可逗号分隔给多个。非数字或超出 1–65535 是用法错误、退出码 `2` |
| `--user` | `IMEX_USER` | 按未设置 | 用户名 |
| `--password` | `IMEX_PASSWORD` | 按未设置 | 口令；`ENC:` 密文照常按 `IMEX_KEY` 解密 |
| `--database` | `IMEX_DATABASE` | 按未设置 | 数据库名 |

- **优先级：命令行显式写下的选项 > 环境变量 > 选项的内置默认值。** 判据是这个选项在命令行上被写过没有，不看取值，因此 `IMEX_USER=svc` 时 `imex export -u root` 用的仍是 `root`，`IMEX_PASSWORD=pass` 时 `imex export -p ""` 用的仍是空口令。同理 `IMEX_ENGINE=pg` 时显式写下的 `-E mysql` 用的仍是 `mysql`。`--engine` 是唯一没有内置默认值的连接选项，优先级链对它只剩「显式 flag > 环境变量」：两者都不给就是必输错误。
- **空白等于没设**：变量不存在、为空、或去掉首尾空白后为空，都退回内置默认值（`--engine` 没有默认值，空白即视为没给这个必输项，由 `parseEngine` 报错退 2）；供值的变量两端空白会被去掉。
- **缺值提示点名两个来源**：`--password` 是最常被放进环境的必填项（同样没有默认值的还有 `--engine` 与 `--database`；`--engine` 另由 `-E`／`IMEX_ENGINE` 满足），缺失时的用法错误文案为 `--password is required (or set IMEX_PASSWORD)`，export、import、`list`、`show` 四条命令一字不差（`cmd/conn_env_test.go` 钉前两条，`cmd/list_test.go`/`cmd/show_test.go` 钉后两条）。它是一句静态文案，只说明「这个值有两个来源」：写了 `-p ""` 而 `IMEX_PASSWORD` 有值时，按优先级用的仍是那个空值、打出的仍是这句提示，此时该改的是命令行上的空值而不是环境变量。
- **日志只出现变量名，绝不出现值**：有变量供值时记 INFO `connection values supplied by environment variables="[IMEX_USER IMEX_PASSWORD]"`。这条记录同样进 `--messages` 文件，所以口令（含 `ENC:` 密文）不会落到任何产物里。
- 这与四个全局开关的语义**相反**，是刻意的：`IMEX_ERROR_STACK`/`IMEX_ECHO_SQL_VALUES`/`IMEX_NO_SQL_TAG`/`IMEX_LOG_FORMAT` 是**覆盖**（布尔与布局只有「打开/选一个」这一维），连接变量（必输的 `--engine` 由 env 供值算满足，其余）是**默认值的来源**（让 env 压过命令行写下的地址，同一条命令就会连到操作者没写的那个库）。
- `--compress` 只有显式 flag 一种来源，**没有 `IMEX_COMPRESS` 等环境变量覆盖**（项目规矩：环境变量仅在用户明确支持时才提供）：导出优先级为**显式 `--compress` > 内置默认 `none`**，导入为**显式 `--compress` > 按 `.zst` 后缀自动推断**。非法值（如 `gzip`）与非法 flag 一样是用法错误退出 2。

### PostgreSQL 引擎（`--engine pg`）

加 `--engine pg` 即连 PostgreSQL（驱动 `github.com/jackc/pgx/v5`，直连明文 TCP，连接 URL 固定 `sslmode=disable`）。默认端口随之变成 `5432`——但只在命令行没写 `-P`、环境也没给 `IMEX_PORT` 时生效。本轮在 PostgreSQL 14.24 上实测。取值不区分大小写、裁两端空白，`--engine PG`、`--engine " pg "` 与 `--engine pg` 是同一台服务器、同一套语句、同一份产物（131 轮统一）；配置回显仍照你写的拼写打印，那行记的是「这次给了什么」。

```bash
imex export --engine pg -h 127.0.0.1 -u pgprobe -p pass -D pgprobe \
  -q "SELECT * FROM users" -o /backup/users.del
imex import --engine pg -h 127.0.0.1 -u pgprobe -p pass -D pgprobe \
  -i /backup/users.del -t users
imex list --engine pg -h 127.0.0.1 -u pgprobe -p pass -D pgprobe tables
```

**能用的**：`export -f del|parquet|sql`（单线程，或 `--threads 1–256` 并行分片导出）、`import -f del|parquet` 的 `--mode insert|replace|insert_update` 与 `--threads 1–256`、`list` 的十个对象（`dbs`/`sche`/`tab`/`col`/`idx`/`trg`/`proc`/`func`/`evt`，`views` 无简称用全名；PG 只拒 `evt` 事件）。MySQL 一侧的行为与产物一字未变，`--engine` 不给就是 `mysql`。

`--mode replace` 在这一引擎上是「`DELETE FROM 表`，不带任何会话开关」：MySQL 侧那句 `SET FOREIGN_KEY_CHECKS=0` 是 MySQL 语法，pg 没有等价设置，工具不发也不编造。代价是引用完整性关不掉——被别的表引用的表在清空时报 `SQLSTATE 23503`、退出 `1`，且原有行一条不少（实测 `parent` 两行仍在）。这是两引擎的真实行为差异，不是缺陷。

`--mode insert_update` 的冲突键由目录表读出而不是猜：有主键用主键（其余唯一键另记一条 warn，因为 `ON CONFLICT (a)` 不会在 `b` 的冲突上触发而 MySQL 会）；无主键但只有一把唯一键就用它；无主键且有**两把以上**唯一键则退出 `1`，并且发生在写入任何数据之前。没有主键也没有任何唯一键时语句退回普通 `INSERT` 并给出 warn（重复导入会翻倍），与 MySQL 侧同口径。PostgreSQL 对新行和被改行都记 1 行受影响，`RowsAffected` 分不出插入与更新，所以这条语句带 `RETURNING (xmax = 0)` 逐行回执，`inserted`/`updated` 按回执计数、`unchanged` 由「文件行数 − 回执行数」得出；子句末尾另有 `IS DISTINCT FROM` 守卫，值已经完全相同的行不改写，实测那一行的 `xmin` 与 `ctid` 都不动，与 MySQL 记 0 受影响行的口径一致。文件里**同一个冲突键出现两次**时两引擎不同：这些行落进同一条语句时 PostgreSQL 拒绝执行（`ON CONFLICT DO UPDATE command cannot affect row a second time`，`SQLSTATE 21000`）、整个导入回滚并退出 `1`，MySQL 则按文件顺序逐行应用、最后一条生效；给同一份文件加 `--batch-size 1` 后两侧结果与计数一致，工具不替你重排或去掉文件里的行。

**不能用的**（连库之前就被拦下，退出码 `2`，文案点名原因；这张表就是方言层的数据，见 `internal/backend/refusals_postgres.go`——按 export / import / list / show 四条命令各存一份有序规则，MySQL 那份为空，`cmd` 只负责把命中的规则套进同一句模板）。**导入侧 (`--engine pg`) 已无任何拒绝规则**，下表只是导出侧、list、show：

| 命令 / 选项 | 拒绝理由 |
|-------------|----------|
| `show evt` | PostgreSQL 没有事件调度器，没有可打印的事件定义；定时作业在 `cron` 或 `pgAgent` 里 |
| `list evt` | PostgreSQL 没有事件调度器，定时作业在 `cron` 或 `pgAgent` 里 |
| `export --blob-encoding raw` | `bytea` 走文本协议时裸 NUL 报 `SQLSTATE 22021`，pg 侧恒用 `0x` 十六进制，关不掉 |

曾经被拒、现已放行的：`export --threads > 1` 的并行分片导出——分片元数据改读 `pg_catalog`（主键／唯一键／列类型／行数估计）、标识符用双引号、占位符用 `$n`、边界采样与 `MIN/MAX` 也按 pg 方言，每个 worker 各自开 `BEGIN ISOLATION LEVEL REPEATABLE READ`；产物与 `--threads 1` 逐字节一致（含 `BOOL`／`DATE`／`TIMESTAMP`／`FLOAT` 的文本改写），**PG 15／16／17 真库实测通过**；`-f sql` 随 `--sql-dialect` 增量打通（导出按 pg 方言写、导入由方言无关读取器解析后重新绑定，不再整体拒绝）；`--session-var` 与 MySQL 同一口径生效（每条新物理连接执行 `SET`，见上「会话变量」）；`--mode create` 则不是引擎级拒绝，而是从三个引擎整体移除的非法值（任何引擎传入都 `invalid --mode "create"`、退出 2）。

**取值写法与 MySQL 不同**（这是 pg 的原生文本，不是转译成 MySQL 样式）：`boolean` → `t`/`f`；`timestamp` → `2026-01-31 09:26:15.123456`；`timestamptz` → `2026-01-31 09:26:15.123456+08`；`date` → `2026-01-31`；`real`/`double precision` → Go 最短往返写法；特殊值 `infinity`/`-infinity` 原样透传，`±Inf`/`NaN` 写成 `Infinity`/`-Infinity`/`NaN`；`bit(n)`/`bit varying(n)` → 比特串本身（`10100101`、`101`，与 `psql -t -A` 一致；变更记录 129 之前它被当成二进制列打成 `0x3130313030313031`，即那串 ASCII 的十六进制）；NULL 是一个**空字段**（两个分隔符之间没有内容，与 MySQL 侧同一套 DEL 布局规则，不是 `-`）；`bytea` 恒为 `0x…`。

**`--default-charset` 在 pg 侧是 `client_encoding`**，只认五个名字：`UTF8`、`LATIN1`、`GBK`、`GB18030`、`SQL_ASCII`（写 `utf8mb4`/`utf8` 会落到 `UTF8`，`latin1`/`iso-8859-1` 落到 `LATIN1`，`gbk`/`936` 落到 `GBK`，`gb18030`/`5488` 落到 `GB18030`，`ascii`/`us-ascii` 落到 `SQL_ASCII`）。表外取值是用法错误、退出 `2`：`invalid --default-charset "nonsense" with --engine pg: PostgreSQL has no such client encoding (supported: utf8mb4, latin1, gbk, gb18030, ascii)`。

**两级命名空间**：PostgreSQL 是「库 + schema」，而一个连接只能进一个库，所以 `-D` 归连接用，对象范围取该角色 `search_path` 的第一个 schema（`current_schema()`）。要换 schema，由连接角色的 `search_path` 决定，工具不加新选项。不给 `-D` 时默认排除 `pg_catalog`、`information_schema`、`pg_toast` 三个系统 schema，`--all` 取消排除。`list` 输出里那一列的名字仍叫 `database`，pg 下它装的是 schema 名。`list columns`/`list indexes` 仍要求 `--database`，与 MySQL 侧同口径。

### 达梦引擎（`--engine dm`）

加 `--engine dm` 即连达梦 DM8（驱动 `gitee.com/chunanyong/dm` v1.8.23，纯 Go、无 CGO，连接串是驱动自己的 `dm://user:password@host:port?k=v`）。这一引擎**恒以 Oracle 兼容模式连接**——DSN 里固定带 `compatibleMode=oracle`，不给开关，也不提供达梦原生模式。默认端口随之变成 `5236`——同样只在命令行没写 `-P`、环境也没给 `IMEX_PORT` 时生效。取值不区分大小写、裁两端空白，`dm`、`DM`、`" dm "` 与别名 `dameng` 是同一台服务器、同一套语句；`postgres`、`oracle`、`dm8` 这类拼法是用法错误退出 `2`（`invalid --engine "dm8": must be one of mysql/pg/dm`）。

`-u` 与 `-p` 是**原样**写进连接串的，不做 URL 转义（只有 `?` 后面的参数部分才转义）。这是驱动自己的读法决定的：它手写解析这条串——最后一个 `?` 之后是参数、最后一个 `@` 之前是账号、第一个 `:` 分账号与口令——并且**从不解码**，尽管它自己拼串时是转义的。于是转义过的口令到服务器那儿成了字面的 `%23`，达梦回 `Error -2501: Invalid username or password`。实测有 22 个 ASCII 字符会被 `net/url` 转义（`` !"#%'()*/:<>?@[\]^`{|} ``），按同一处「从不解码」的实现它们都读不回来；其中 `#`、`%`、`@` 三个在真实 DM8 上取过样本——141 轮建了三个分别含这三字的账号，修复前一律 `-2501`，修复后登录、导出、导入全部走通。唯一仍然无法表达的取值是口令里含字面 `?`：它会把参数分界挪走，驱动也没给转义的办法（转义版同样读不回来，两种写法都不行）。

> **这一节已有真库往返**（2026-11-05，沙箱内自装的独立 DM8 实例：`DM Database Server 64 V8`、构建号 `03134284604-20260707-335949-20228`、`DB Version 0x7000d`、x64、UTF-8 字符集、`CASE_SENSITIVE=1`、`COMPATIBLE_MODE=0`（服务端）——`compatibleMode=oracle` 是客户端参数，见 2.1.12）。26 列 × 8 行的类型矩阵在 dm→dm 的 DEL 与 parquet 两条路径上各自往返，逐列 NULL 安全比对差异 **0**；dm→MySQL 与 MySQL→dm 也各跑一遍。仍未实测的只剩少数几项（列存储表上的攒批插入、v8.1 这条版本下界、`±Inf`/`NaN` 在其它 DM 版本上的写法、多行 VALUES 的失败形态），逐条见 `docs/requirements.md` 11.2。

```bash
imex export --engine dm -h 127.0.0.1 -u dmprobe -p pass -D DMPROBE \
  -q "SELECT * FROM users" -o /backup/users.del
imex import --engine dm -h 127.0.0.1 -u dmprobe -p pass -D DMPROBE \
  -i /backup/users.del -t users
imex list --engine dm -h 127.0.0.1 -u dmprobe -p pass -D DMPROBE tables
```

**能用的**：`export -f del|parquet|sql`（单线程，或 `--threads 1–256` 并行分片导出；任意 `--query`，DEL 布局修饰项照常生效；`-f sql` 按达梦（Oracle 兼容）语法写：双引号标识符、二进制 `HEXTORAW('..')`、串字面量只翻倍单引号且反斜杠原样）、`import -f del|parquet|sql` 的 `--mode insert`（出厂默认值）与 `--mode replace`（`-f sql` 由方言感知的读取器回放，按目标引擎取达梦语法——`HEXTORAW` 解码为字节、串里的反斜杠当字面量，因此一份达梦 `-f sql` dump 能导回达梦；它是同引擎回放解析器，不读任意外部 Oracle/dexp dump，跨引擎搬运仍走 del/parquet）、`list` 的九个对象（除 `events` 外全部：`databases`、`schemas`、`tables`、`views`、`columns`、`indexes`、`triggers`、`procedures`、`functions`，`tables` 的 `--type base|view|all` 可用）。`list` 八个对象的输出列名与 MySQL 侧逐列相同，解析表头的下游脚本不必为引擎分叉。导入侧的 `--threads` 不在拒绝之列——多 worker 各自攒批发的是同一句方言 INSERT，与引擎无关；导出侧的并行也已放行：分片度量改读达梦的 Oracle 兼容目录（`ALL_CONS_COLUMNS`＋`ALL_CONSTRAINTS` 取主键、`ALL_TAB_COLUMNS` 取列类型与可空性、`ALL_TABLES` 取 `NUM_ROWS`／`BLOCKS`，平均行长按 `BLOCKS × SF_GET_PAGE_SIZE() / NUM_ROWS` 折算），分片语句按达梦语法下发（下一段）。MySQL 一侧的行为与产物一字未变，`--engine` 不给就是 `mysql`。

**并行导出在达梦上与 MySQL 有三处不同**（2026-11-14 真 DM8 实测）：① 达梦没有**行值比较**——`WHERE (A, B) >= (15, 1)` 报 `Error -2007: nearby [15] has error`，所以复合键的分片边界改写成同一序的**字典序展开**（`A > 15 or (A = 15 and B >= 1)`：前缀项一律严格比较、只有最后一项取含等号，否则 `(15, 0)` 这样的行会同时落进相邻两片）。单键边界与 MySQL／PG 同形。② 分片语句是**按目标引擎的语法重新渲染**的：`--query` 过 MySQL 解析器再序列化回文本时，会带上反引号与 MySQL 的反斜杠转义（`'O\'Brien'`）——这两种形态达梦和 PG 都读作语法错误，而单线程路径把用户原文照发、从不遇到。规则是「用户怎么写就怎么发」：标识符裸写（让服务端自己的大小写折叠照常生效），只有该引擎不接受裸写的保留字才加引号（达梦实测 53 个词、PG 15 个词，名单取自解析器关键字域在两个语法位置上真库报错码的逐一分类，不是抄文档）；串字面量解码后按 SQL 标准翻倍单引号重发。MySQL 一侧整个渲染跳过，发出的语句一字未变。③ worker 数 + 1 与 `MAX_SESSIONS` 的预检读 `V$DM_INI`，只持 `RESOURCE` 的普通账号在那里拿 `Error -5504: 没有 […] 对象的查询权限`，因此这条预检对这类账号是惰性的（记 `debug`、不记 `warn`，并行照常跑）。`-f parquet` 与 MySQL／PG 同规则不并行（分片文件无法拼接），`--threads>1` 时自动降级单线程并记一条 info。

`list databases` 回答**库**这一层：达梦一个实例只有一个库，所以它读 `V$DATABASE`、只回一行（本机是 `DAMENG`）；`-D` 在这条命令上过滤库名，并且不写进 DSN——库名不是模式，写进去会在登录时被当成模式名拒掉（`Error -2103`）。**模式**是另一层，用 `list schemas`（简称 `sche`）看：`SELECT DISTINCT OBJECT_NAME FROM ALL_OBJECTS WHERE OBJECT_TYPE = 'SCH'`，不带 `--all` 回 `DMPROBE`、`VPROBE` 两行，`--all` 回全部 7 个（`CTISYS`、`DMPROBE`、`SYS`、`SYSAUDITOR`、`SYSDBA`、`SYSSSO`、`VPROBE`）。选 `ALL_OBJECTS` 而不是 `DBA_USERS`，是因为它不丢 `CTISYS`（内置全文检索模式、无登录账号但 `-D CTISYS` 可用）；也没用 `V$DATABASE`，因为库名不是模式名。它同样不需要 DBA 权限——只持 `RESOURCE` 的普通账号也读到 7 行，而 `SYS.SYSOBJECTS` 对它会报 `No select privilege`。`show schema` 取 `DBMS_METADATA.GET_DDL('USER',…)`：达梦的模式与账号是同一个对象，`GET_DDL('SCHEMA',…)` 报 `-20001 invalid object type`，所以输出是 `CREATE USER … IDENTIFIED BY <PASSWORD>`——口令是服务端元数据层自己的占位符，不能直接重放；`CTISYS` 这类没有账号的内置模式会报 `-20008 object is not found`。

`-D` 在达梦上对表、视图、触发器、例程、列、索引是**模式名**（达梦是「一个角色一个模式」的结构）：它既写进驱动的 `schema` 参数，也是目录查询过滤的 `OWNER`。**这一项区分大小写，且是登录这一关定的**：Oracle 模式把未加引号的名字存成大写，`-D dmprobe` 在 ping 阶段就报 `Error -2103: 无效的模式名[dmprobe]`（实测，六类对象一致），得写 `-D DMPROBE`；目录查询里虽然用 `UPPER(OWNER) = UPPER(?)` 比较，但那层容错发生在登录之后，够不着这个错。`list schemas` 上 `-D` 过滤 `OBJECT_NAME`、`list databases` 上过滤库名 `NAME`，这两条命令不把 `-D` 写进 DSN（不存在的名字回 0 行，而不是登录失败），也只有在这两条上小写是认的。不给 `-D` 时 `list schemas`/`list tables` 默认排除服务端自带的系统模式 `SYS`、`SYSDBA`、`SYSSSO`、`SYSAUDITOR`、`CTISYS`（实测名单：前四个在 `DBA_USERS` 里，`CTISYS` 是全文检索用的内置模式、无登录账号但持有 `SYSCONTEXTINDEXES`），`--all` 取消排除。`-u` 不能为空，为空在建连之前退出 `2`（`--user is required for --engine dm`）。标识符用双引号包裹、内部双引号翻倍（`a"b` → `"a""b"`）；Oracle 模式把未加引号的名字折成大写，要保住原名大小写唯有加引号这一条路。

`list views`／`list triggers`／`list procedures`／`list functions` 读 `ALL_VIEWS`／`ALL_TRIGGERS`／`ALL_PROCEDURES` 而不是 `DBA_*`：实测同一台服务器上，只持 `RESOURCE` 的普通账号查 `SYS.DBA_VIEWS`／`DBA_TRIGGERS`／`DBA_PROCEDURES` 一律 `Error -5504: 没有 […] 对象的查询权限`，而三张 `ALL_*` 视图正常返回它有权看到的行。四者的列名与 MySQL 侧逐列相同，但达梦目录缺的信息印成空格子、不猜：`list views` 的 `check_option` 无处可读——`ALL_VIEWS.TEXT` 只有查询文本，`CREATE VIEW … WITH CASCADED CHECK OPTION` 只在 `DBMS_METADATA.GET_DDL` 的产物里（`show vw` 打的就是它）；`is_updatable` 只有一个候选列 `READ_ONLY`，本构建 244 行全是 `NULL`，映射写好但当前恒空；`security_type` 是实测常量 `DEFINER`（普通账号拿到视图的 `SELECT` 授权后能读视图、读基表却报 `-5504`，即按属主权限执行）。`list triggers` 的 `timing` 由 `TRIGGERING_TYPE` 折掉行模式（`BEFORE ROW`→`BEFORE`、`INSTEAD OF ROW`→`INSTEAD OF`），`event` 原样输出——达梦允许一个触发器挂多个事件，存成 `DELETE OR INSERT OR UPDATE` 这样的一格，MySQL 的一触发器一事件表达不了；`statement` 是 `TRIGGER_BODY`——它在本构建里存的是整段触发器源码（含 `CREATE OR REPLACE TRIGGER …` 头），与 MySQL 的 `ACTION_STATEMENT` 只放 body 不同；达梦没有 body-only 的列，故原样输出、不在 SQL 里猜切点。`list procedures`／`list functions` 没有 `DBA_ROUTINES` 可用（`SELECT COUNT(*) FROM SYS.DBA_ROUTINES` 报 `-2106 无效的表或视图名`），改读 `ALL_PROCEDURES` 并只取顶层例程（`PROCEDURE_NAME IS NULL`）：包本身是 `OBJECT_TYPE='PACKAGE'`、包子程序各占一行并带自己的 `PROCEDURE_NAME`，不过滤会把一个包当成一个例程；`security` 由 `AUTHID` 映射成 `DEFINER`／`INVOKER`，`deterministic` 目录里就是 `YES`／`NO`，`data_access` 没有对应列、留空。

`list indexes` 只列**声明过的**索引，达梦给每张表自动建的那一个聚簇索引不在其中：它叫 `INDEX335554xx`、`INDEX_TYPE` 是 `CLUSTER`，`DBMS_METADATA.GET_DDL` 的产物里根本没有列清单（`CREATE OR REPLACE CLUSTER INDEX … ON "DMPROBE"."FX_DST"( STORAGE(ON "MAIN", CLUSTERBTR) ;`），`DBA_IND_COLUMNS` 因此没有它的行，与 `DBA_IND_COLUMNS` 的内连接自然把它挡在外面。这样才对得上 MySQL：`information_schema.STATISTICS` 也不会为一张没声明索引的表虚构一行（实测 MySQL 8.0.46 同形状的表只回表头）。所以 `list indexes -D DMPROBE -t FX_DST` 回 0 行不是漏行——那张表确实只有聚簇索引，没有主键也没有二级索引；建表时写了 `CLUSTER PRIMARY KEY` 的另算，它的索引有列清单（一行，`UNIQUE`／`CLUSTER`），照常出现。`seq` 原样输出，函数索引在达梦里是 `-1`、`index_type` 是 `FUNCTION-BASED NORMAL`，不折成 MySQL 的从 1 开始。

**连接超时（156 轮修复）**：达梦驱动 `gitee.com/chunanyong/dm` v1.8.23 在建连之后**不设任何 socket 超时**，且其单机连接路径把调用方 context 丢成 `context.Background()`，所以服务端「TCP 接了但不回应」（容器休眠、服务僵死、半开防火墙）时旧版会**永久挂起**，日志停在 `list config` 之后、没有任何输出。现在 `--connect-timeout`（默认 5s）真正约束 TCP 拨号与登录握手，`--socket-read-timeout`／`--socket-write-timeout`（默认 5m）约束握手之后的每次读写，`list`／`show`／`exec` 的语句另有 context deadline 兜底。冻结 DM8 容器实测：旧 `v0.31.0` 12 秒外层强杀仍卡住，修复后 **4.10 秒**退 1 并报 `i/o timeout`／`context deadline exceeded`，恢复容器后 `list dbs` 秒回 5 行。想更快报错就调小这两个时长（如 `--connect-timeout 3s --socket-read-timeout 10s`）。注意 `export`／`import` 的数据读写阶段仍是裸查询，只有建连与 ping 受这层保护。

**不能用的**（连库之前就被拦下，退出码 `2`，文案点名原因，形状与 pg 侧一致；这张表同样是方言层的数据，见 `internal/backend/refusals_dameng.go`）：

| 命令 / 选项 | 拒绝理由 |
|-------------|----------|
| `show evt` | DM8 Oracle 模式没有 MySQL 式的事件调度器，没有可打印的事件定义；定时任务在 DM 的 job 包里 |
| `list events` | DM8 Oracle 模式没有事件调度器，没有可列的事件；定时任务在 DM 的 job 包里。其余九个对象都可用（`views`／`triggers`／`procedures`／`functions` 读 `ALL_*`，见上） |
| `--mode insert_update` | 方言层的 upsert 在达梦上根本没实现，绕过 CLI 直接调库的调用方同样失败 |
| `--blob-encoding raw` | 达梦拒绝文本值里出现 NUL 字节，二进制列恒以 `0x` 十六进制写出，关不掉 |

> `--mode create` 不在上表：它不是达梦级拒绝，而是从所有引擎整体移除的非法值（任何引擎传入都 `invalid --mode "create"`、退出 2）。`--session-var` 在每个引擎上均已放行：MySQL 走 DSN 参数、pg 与 gauss 执行 `SET name = value`、达梦翻译成 `ALTER SESSION SET '<参数名>' = <值>`（见上「会话变量」）。

**取值写法**：驱动对每一个日期时间类型都交回 Go 的 `time.Time`，工具把它重排成达梦自己打印的样子——Oracle 模式的 `DATE` 带时分秒，写成 `2026-01-31 09:26:15`（按日期处理就会把时间部分丢掉）；`TIMESTAMP`/`DATETIME`/`DATETIME2` 同形后跟最多六位小数、尾零不印；`TIME` 写成 `15:04:05`；四个 `WITH TIME ZONE` 类型在各自形态后**保留偏移、不折成 UTC**，服务器给 `2024-05-06T07:08:09.123456+08:00`，文件里就是 `2024-05-06 07:08:09.123456+08:00`。`BIT`/`BOOLEAN` 一律写成一个数字（`1`/`0`）。二进制列（`BLOB`/`RAW`/`LONG RAW`/`BINARY`/`VARBINARY`/`LONGVARBINARY`/`IMAGE`）恒为 `0x…`。`+Inf`/`-Inf`/`NaN` 照达梦存的样子写出，不做归一。NULL 是一个空字段、空串是 `""`，与 MySQL 侧同一套 DEL 布局规则。

**导回达梦时的偏移量写法**：带时区的三个时间戳类型（`TIMESTAMP WITH TIME ZONE`、`DATETIME WITH TIME ZONE`、`TIMESTAMP WITH LOCAL TIME ZONE`）在导入侧会被补一个空格再发出去——文件里是 `…:09.123456+08:00`，绑进语句的是 `…:09.123456 +08:00`。达梦 Oracle 模式的字面量解析只认后者，前者一律 `Error 6015: Invalid datetime type format`、整批一行不进（141 轮实测：`+08:00`、`-07:00`、`+00:00` 三种偏移、0/3/6 位小数、`0001-01-01` 都在加空格后按同一时刻入库；`+0800` 这种没冒号的写法与 `[]byte` 绑定都读不进去，各报 `6015` 与 `6007`）。这条改写只认「偏移量直接贴在秒后面」的形状，已经带空格的、不带偏移的、以及 varchar 里恰好长成这样的值都原样发出；它由目标列的类型判定，因此 MySQL 与 PostgreSQL 两侧的行为一字不变，产物文件的字节也不变（同一张 26 列表用修复前后两个二进制各导一次，产物逐字节相同）。`TIME WITH TIME ZONE` 是另一回事：达梦对它的字符串绑定无论加不加空格都报 `Error 6103: Invalid datetime value`，只有 Go 的 `time.Time` 才收，因此这一列的 DEL/parquet 往返在达梦侧走不通，工具不伪造。

**绑进达梦时的取值形状**（142 轮）：达梦驱动会把交给它的**文本**再用 64 位浮点解析一遍，所以 15 位以上的数字会漂、超过 int64 的整数会**静默回绕**、而 `BIT`/`BOOLEAN` 列只认 `"0"`/`"1"`/`"true"`/`"false"` 四个词，别的一律落 `0`。导入侧因此按目标列的类型改绑定形态（不是改文件）：`NUMBER`/`DECIMAL`/`NUMERIC` 走驱动的精确小数（实测 `899999999999999.99999` 原样落库，旧二进制落 `900000000000000`；`99999999999999999999` 进 BIGINT 现在是服务器的 `Error -6102: Digital overflow`，旧二进制悄悄存成 `7766279631452241920`），`TINYINT`/`SMALLINT`/`INT`/`BIGINT` 先按四舍五入远离零取整再精确绑定（与今天文本路的落点一致，只把越界的那些从回绕换成报错），`BIT`/`BOOLEAN` 归一到「非零即 1」，parquet 与 `--blob-encoding hex` 转储里的原始字节进数值列时先变成它承载的无符号整数文本（`0xaa`→170，旧二进制整批 `Error 6007: Data convertion error`）。MySQL 与 PostgreSQL 一侧什么都不改：两侧对每一列都交回「原样绑定」，同一份夹具导进 MySQL 的 `DECIMAL(20,5)` 在修复前后逐字节同值。

**跨引擎导入达梦时，二进制与 `BIT` 列请用 `--blob-encoding hex` 或 parquet**：MySQL 的 DEL 转储默认把 `BIT`/`BLOB` 的存储字节**原样写在字段的引号里**（只有字符集装不下这些字节时才强制 `0x…`），那种串到读取器手里已经是文本、没法和真正的列内容区分。工具只把「不含任何可打印字节」的短串（≤ 8 字节）按载荷处理——`BIT(1)` 的 `0x01`/`0x00` 因此能正确落 `1`/`0`；而像 `BIT(8)` = `0x41`（恰是字符 `A`）这种含可打印字节的载荷**故意不猜**，它仍按文本走，结果是 BIT 目标落 `0`、数值目标报 `6007`。要可靠地搬这些列，导出时加 `--blob-encoding hex`（`0x…` 记法），或改用 `-f parquet`（按文件自己的 schema 认字节）：实测这两种写法在达梦的 `BIT`/`BOOLEAN`/`INT`/`NUMBER`/`FLOAT` 五类目标上逐格正确落库。

**把这份文件导进 MySQL/PostgreSQL 时怎么建列**（现测，MariaDB 10.6.23 严格模式与 PostgreSQL 14.24）：`DATE`/`TIMESTAMP`/`DATETIME` → `DATETIME`/`DATETIME(6)`（pg `timestamp`），**不要**建 `DATE`——那一列会把时分秒静默截掉，导入退出码仍是 `0`；带 `WITH TIME ZONE` 的列 pg 建 `timestamptz` 直接可用，MySQL 没有任何日期时间列能接 `'…+08:00'`（一律 `Error 1292`），要么建 `VARCHAR`/`TEXT`，要么在导出语句里由服务端先剥掉偏移；`BIT`/`BOOLEAN` → MySQL 建 `TINYINT(1)` 总可用；`BIT(1)` 自 `v0.23.0` 起也能直收 DEL 里的对端布尔文本 `'1'`/`'0'`（旧的 `Error 1406` 在 DEL 路径已消除，见变更记录 144），自变更记录 211 所指轮次（**尚未发版**）起 `-f sql` 路径同样收——对端 SQL 转储里的 `bit(1)` 文本一样落进 MySQL 的 `BIT(1)`（实测 `1=1、2=0、3=NULL、4=1`，DEL 与 SQL 两格式同值），惟 parquet 的 BIT 载荷仍建议 `TINYINT(1)` 或按上一条加 `--blob-encoding hex`；pg 的 `bit(1)`/`boolean`/`smallint` 都可用；**MySQL 自己的 `BIT` 产物回导 MySQL 时按目标列的宽度原样落库**（变更记录 211）：`--blob-encoding auto`／`raw` 的 DEL 与 SQL 会把 `bit(8)=0x30` 的存储字节直接写进引号（落到读取器手里就是字符 `0`），这类值过去会被 `BIT(1)` 的折叠误当成布尔文本、静默落 `0`（48→0、49→1，退出码仍是 `0`），现在折叠**只在目标列宽为 `bit(1)` 时生效**，宽 BIT 列一律原样绑定，因此同一张表导回来仍是 `48/49/50`；折叠所需的宽度由 MySQL 的列目录语句自己给出（`bit(8)` 这种带宽度写法只对 MySQL 生效，其余引擎的类型词照旧）；对端转储里的 `bit(8)`／`bit(16)` 仍是文档化边界——pg 打的是比特串文本（`10100101`），原样绑定落不进 8 位宽的列，照旧 `Error 1406`；**pg 的 `boolean` 文本自 `v0.50.0` 起直接落进 MySQL 的任意数字列**：`TINYINT(1)`／`INT`／`BIGINT`／`DOUBLE`／`DECIMAL(10,2)` 五种目标 × DEL／SQL／parquet 三种输入格式实测 15/15 逐格相等（此前三种格式一律 `Error 1366 (22007): Incorrect integer value`，挂账与修复见变更记录 209／210）——绑定适配器把 `t`／`f`（pg 在 DEL 与 parquet 里的写法）与 `true`／`false`（pg 在 SQL dump 里的写法）折成数字文本，且只对**数字列**生效：字符列照原样收 `t`，MySQL 自己的产物（数字文本、`0x` token、`--blob-encoding auto/raw` 的原始字节）一字未改。`bit(8)`／`bit(16)` 与带偏移的 `timestamptz` 仍是文档化边界（`Error 1406`／`Error 1292`，形态与 `v0.49.1` 实测一致）；`FLOAT`/`DOUBLE` 若可能存 `±Inf`/`NaN`，MySQL 侧建 `TEXT`/`VARCHAR`（`DOUBLE` 报 `Error 1366`），pg 侧 `double precision` 认这三种拼法；零值时间 `0001-01-01 00:00:00` 超出 MySQL `TIMESTAMP` 的范围，用 `DATETIME`；`VARCHAR2` 里的长数字串照字符落库，别默认建 `BIGINT`（26 位就 `Error 1264`）。逐列细节见 `docs/requirements.md` 的 2.1.12 与 11.2。

**批次与超时**：占位符是位置 `?`，与 MySQL 同形，攒批 INSERT 每行重复 `(?,?)`；单条语句参数上限 65535。批次字节预算这一维在达梦没有可证的等价物（Oracle 模式没有 `max_allowed_packet` 那种会话可见的语句字节上限），因此取刻意保守的 **4 MiB** 回退值，日志直说按 4 MiB 估——宁可批次小，也不赌服务端会收下更大的语句。超时按驱动自己的单位换算：`--connect-timeout` 进 `connectTimeout`（**毫秒**），`--socket-read-timeout` 向上进位进 `socketTimeout`（**秒**）；`--socket-write-timeout` 在驱动侧没有对应参数，它不改变达梦连接的写超时。

`--mode replace` 在达梦上就是一条 `DELETE FROM "表"`：达梦没有会话级「关掉外键检查」的开关，工具不发也不编造那两句。代价与 pg 侧同性质——被别的表引用的表在清空时由服务端报引用完整性错误、退出 `1`，原行一条不少。

瞬断重试只认驱动自己那四个连接层错误码（`6001` 通信异常、`9007` 未知网络、`9008` 无效连接、`20001` 连接切换失败），其余一律终态；`6001` 这一条是在沙箱里对着无人监听的 5236 端口实测出来的，其余三个照驱动源码收录。负数码与超出 16 位的正码不参与匹配，免得截断后把一条注定失败的语句误判成可重试。

**已知风险**：① 达梦手册言明多行插入「不支持列存储表」，向列存表导入时攒批 INSERT 可能报错——第一版不特化，遇到就原样透传服务端错误；② `V$DM_INI` 与 `DBA_*` 的可见性依角色权限而定，读不到时连接上限与探列各走自己既有的失败路径。

### 跨语法定义输出（`show --sql-dialect mysql`）

`show` 的默认口径是「服务器存的是什么就打印什么」，一条字节都不改。`--sql-dialect` 是这套口径上目前唯一承认的例外，也是唯一一个**由系统目录重建**、而不是**改写原文**的转换：工具读达梦 Oracle 模式的目录视图，自己拼一条 MySQL 的 `CREATE TABLE`。

为什么不改写原文：本轮把达梦 `GET_DDL` 的原文（一张 18 列表，521 B）直接喂给 `imex exec -E mysql`，服务端第一件事就是把它退回——`Error 1064 (42000) ... right syntax to use near '"IMEXIT"."DDL194OK"'`。达梦的 `IDENTITY(1, 1)`、`"双引号"."对象"`、`STORAGE(ON "MAIN", CLUSTERBTR)`、`NOT CLUSTERBTR` 这些形态在 MySQL 里没有一个同义写法，逐 token 改写等于把「读不懂」换成「读得懂但猜」，猜错的一方永远是拿这份 DDL 建表的人。由目录重建则相反：每一格事实都来自服务器的目录，打印不出来的一格就报错、不静默省略。

**两种对象可转**（`--sql-dialect mysql`）：`show table`（表，下面详述，走目录重建）与 `show view`（视图）。视图没有可重建的结构化目录形态，唯一权威是 `GET_DDL('VIEW',…)` 的原文，因此它走**受控的方言转换**：拆出 `CREATE [OR REPLACE] VIEW <名> AS <SELECT> [WITH … CHECK OPTION]` 外壳，把 `"双引号标识符"` 改成 MySQL 的反引号、`NVL` 改成 `COALESCE`，SELECT 体经词法扫描逐 token 透传；凡遇到 MySQL 无对等物或语义相反的 Oracle 构造就**点名拒绝、不猜**——`||`（Oracle 拼接、MySQL 是逻辑 OR）、`ROWNUM`、`DECODE`、`NVL2`、`(+)` 外连接、`CONNECT BY`、`SYSDATE`/`SYSTIMESTAMP`、`MINUS` 都在拒绝清单里，字符串字面量里的同名词不算。真库取证：达梦 `FX_V`／`FX_V_CO`／`FX_V_FIXED` 三个视图（含带 `WITH CASCADED CHECK OPTION`、带 schema 限定的）转出的 MySQL DDL 在真实 MySQL 8.0 上全部建成且查询返回正确行；带 `||` 的视图按上述理由被拒绝。**其余五种对象明确拒绝**（在建连前即报，文案点名障碍）：触发器（PL/SQL 体、`INSTEAD OF`、多事件无 MySQL 对等）、存储过程与函数（PL/SQL 声明与控制流）、schema（达梦的 schema 是 user、MySQL 是 database，且口令在目录里已脱敏为 `<PASSWORD>`）、event（达梦无事件调度器、无源可转）。

**读的六条目录语句**（面⑤，每条都照 `db interaction` 回显并带参数标记，实现见 `internal/ddl/catalog_dameng.go`）：`ALL_TABLES`＋`ALL_TAB_COMMENTS`（表名、分区/临时表两个形状、表注释）、`ALL_TAB_COLS`（列名、类型词、字节长与字符长、精度与标度、可空、默认值原文、虚拟列与隐藏列）、`SYS.SYSCOLUMNS`＋`SYS.SYSOBJECTS`（自增列标记——Oracle 兼容视图里没有这个事实，实测 `ALL_TAB_COLUMNS` 无自增列、`ALL_TAB_IDENTITY_COLS` 报 `-2106`，而 `INFO2=1` 恰好只指标记列；`IDENTITY(种子, 增量)` 的种子与增量在目录里读不到，因此打印 `AUTO_INCREMENT` 时记一条 `WARN`，不编一个起点）、`ALL_COL_COMMENTS`、`ALL_CONSTRAINTS`＋`ALL_CONS_COLUMNS`（主键/唯一/外键/检查四类，先按约束名聚列再分类，并记下约束已占用哪个索引）、`ALL_INDEXES`＋`ALL_IND_COLUMNS`（约束占过的索引在此扣掉，不重复打印；`INDEX_TYPE='CLUSTER'` 是达梦给每张表自己的聚簇存储键、每表恰一条——实测全库 **343** 条 CLUSTER 对 **59** 条 NORMAL 与 **8** 条 VIRTUAL，连没有任何约束的 `T_ID_B` 也有一条——而 InnoDB 的主键本就是同一件东西，故这一条扣掉不打印；其余非 `NORMAL` 的写法一律拒绝，`VIRTUAL` 就是这台服务器上外键支撑索引的写法）。`ALL_PART_TABLES`／`ALL_TAB_PARTITIONS` 刻意不读：`ALL_TABLES.PARTITIONED` 在这台服务器上已经回答了分区这个问题，一个事实放两处就是两处会不一致。

**允许放大与重述**（不损失任何已存事实，故不拒绝）：`REAL`→`double`、`FLOAT`→`double`（`BINARY_FLOAT`→`float`）、`NUMBER`/`DECIMAL`/`NUMERIC` 按标度 0 落整数类型（≤3→`tinyint`、≤5→`smallint`、≤7→`mediumint`、≤9→`int`、≤18→`bigint`、其余 `decimal(p,0)`）、按字节定宽的 `VARCHAR` 用同一个数字当 MySQL 字符数、超过 16383 字符的 `VARCHAR`→`longtext`、超过 65535 字节的 `VARBINARY`→`longblob`、达梦 `DATE`（本带时分秒）→`datetime`、`DATETIME`→`datetime(6)`。

**拒绝清单**（每条都点名对象，本轮真库实测文案）：分区表 ``IMEXIT`.`T_PART194` is a partitioned table: the partition rule is not printed, so a MySQL copy of its columns would not be the same table``；带外键的表 ``IMEXIT`.`X142_FK_CHILD` carries a referential constraint (FK_CH -> CONS134218807): show prints one table, and a foreign key would point at a table this statement does not create``；生成列 ``column `FULLNAME` is generated from ((CODE || '-') || CODE): a generation expression is Oracle grammar, and this build does not rewrite expressions``；带偏移的时间类型 ``column `TSTZ` has type DATETIME WITH TIME ZONE: MySQL has no datetime type that carries an offset, and dropping one changes what an instant means``；自增列不是整个主键 ``column `A` is an IDENTITY column but is not the whole primary key: MySQL requires an auto-increment column to stand alone in the key``；以及默认值不是可打印的字面量、`CHECK` 约束、禁用中的约束、临时表、隐藏列、目录里读到的未知列标记、索引名超 64 字符、键列宽度超 InnoDB 的 3072 字节。

**真库往返取证**（DM8 夹具 `IMEXIT.DDL194OK`：18 列、`IDENTITY` 主键、唯一索引、两列普通索引、表注释与带引号的列注释，3 行数据 `ID` = 1、2、7）：打印的定义 **641 B**，`imex exec -E mysql -f` 在 MariaDB 10.6.23 上退出 **0**（一条 `CREATE TABLE` 建出同名同列的表）；`imex export -E dm` 取该表 3 行、`imex import -E mysql` 落进刚建的表得 `read=3 inserted=3 failed=0 bytes=400`；两侧各以 `--blob-encoding hex` 导出一份 DEL 后逐格比对，**3 行 × 18 列 = 54 格全部相等**（三处按文档化的渲染差归一：`3.5` 对 `3.5000` 的标度补零、`10:11:12` 对 `10:11:12.000000` 的秒尾零、空字段与 `NULL` 同义），其余一律逐字节相同。同一条命令不加 `--sql-dialect` 时仍是 1 条 `DBMS_METADATA.GET_DDL` 语句、达梦原文；加上之后是 6 条目录语句，`show config` 记录多一个 `dialect=mysql` 键。

`auto` 的判定与 `export`/`import` 的 `-f sql` 共用同一个函数（`config.NativeDialect(engine)`）：引擎→原生语法的对应表只有一处，`--sql-dialect auto` 在三条路径上说的是同一件事。

### GaussDB / openGauss 引擎（`--engine gauss`）

加 `--engine gauss` 即连 GaussDB / openGauss（`gaussdb`、`opengauss` 是同一个取值的别名，不区分大小写、裁两端空白）。它说的是 PostgreSQL 线协议，因此连接、绑定、攒批、快照与导入流水线全部复用 pg 的实现（`jackc/pgx/v5`、`sslmode=disable`），默认端口也随之是 `5432`。实测环境是 **openGauss-lite 5.0.3（build 89d144c2，`server_version` 9.2.4）**，单节点、md5 认证。

```bash
imex export -E gauss -h 127.0.0.1 -P 5432 -u gaussdb -p pass -D omm \
  -o /backup/users.del -q "SELECT * FROM users"

imex import -E gauss -h 127.0.0.1 -P 5432 -u gaussdb -p pass -D omm \
  -i /backup/users.del -t users
```

**与 PostgreSQL 的差别只在下发语句的兼容层**，pg／mysql／dm 三家的语句一个字节都没改：

| 面 | PostgreSQL 的写法 | Gauss 上改成 |
|---|---|---|
| 生成列探针 | `pg_attribute.attgenerated`／`attidentity` | `information_schema.columns` 的 `is_generated`／`is_identity`（9.2 内核没有那两列，用旧查询每次导入都会打一条 42703 的 WARN） |
| 唯一键探针 | `FROM (…) x, LATERAL unnest(x.indkey) WITH ORDINALITY` | `information_schema.table_constraints` ⋈ `key_column_usage`（9.2 不解析 `LATERAL`／`WITH ORDINALITY`，`list idx` 与 `insert_update` 的预检都走这条） |
| upsert | `ON CONFLICT (键) DO UPDATE` | 不发（服务端根本没有 `ON CONFLICT`，`--mode insert_update` 在连库前退出 `2`） |
| `show tab` | 从系统目录重建 DDL | 原生 `pg_get_tabledef(regclass)`，其文本自带 `SET search_path` 头、`WITH (orientation=row, compression=no)` 子句与结尾分号（工具不再追加第二个 `;`） |

**`-f sql` 的方言**：`--sql-dialect auto` 现在把 gauss 归到 **pg 语法**（旧版本曾落到 MySQL 语法，产物里的反引号与 `0x` 十六进制在真库上直接报 `syntax error`）。同一张表用 `-E gauss` 与 `-E pg` 导出的 SQL **逐字节相同**，且这五行 `INSERT` 交给 openGauss 客户端回放时 5/5 落库。导入侧读取器按同一判定解析，因此 gauss 的 dump 能导回 gauss。

**能用的**：`export -f del|sql|parquet`（含 `--threads 1–256` 并行分片，分片键与统计改用 `information_schema`）、`import -f del|sql|parquet` 的 `--mode insert|replace` 与 `--threads`、`list` 的十个对象（`dbs`/`sche`/`tab`/`col`/`idx`/`trg`/`proc`/`func`/`evt`，`views` 无简称用全名）、`show tab`（`tab`/`table` 两个拼法）。`export`／`import`／`list idx`／`show tab` 与 `-E pg` 的实测结果一致：10 列 5 行（含中文、引号、换行、NULL、`bytea`、`NUMERIC`、`CHAR` 补空格）三种格式往返，双向 `EXCEPT ALL` 差异均为 0。

**被拒的**（都在连库前退出 `2`，不拨号）：`--mode insert_update`（服务端无 `ON CONFLICT`）、`--blob-encoding raw`（服务端拒绝文本值里的 NUL，`bytea` 恒写 `0x…`）、`list events`（无事件调度器）、`show` 除 `tab` 外的六个 kind（没有等价的定义函数，提示改用 `pg_dump`）。`--default-charset` 与 pg 用同一张 `client_encoding` 映射表，文案里点的是 `--engine gauss`。

> **边界**：这里测的是**开源单节点 openGauss Lite**，不是商业 GaussDB / DWS。DWS 的 `pg_get_tabledef` 是三参数签名（带 `DISTRIBUTE BY`），商业版默认 sha256 认证而 pgx 说 md5，分布式与列存未验证。


### 并行导出

```bash
# 自动检测主键并并行导出（4线程）
imex export -h 127.0.0.1 -u root -p password -D mydb \
  -o /backup/users.del \
  --threads 4 \
  -q "SELECT * FROM users"

# 指定分片键进行并行导出
imex export -h 127.0.0.1 -u root -p password -D mydb \
  -o /backup/orders.del \
  --threads 8 \
  --shard-key order_id \
  -q "SELECT * FROM orders"

# JOIN 查询自动降级为单线程（智能检测）
imex export -h 127.0.0.1 -u root -p password -D mydb \
  -o /backup/user_orders.del \
  --threads 4 \
  -q "SELECT u.name, o.order_id FROM users u JOIN orders o ON u.id = o.user_id"
# 注意：检测到 JOIN，自动使用单线程导出
```

> Parquet 格式不支持并行导出（分片文件无法拼接），`--threads>1` 时会自动降级为单线程。
>
> 并行导出的探测/分片 SQL 里，注入的分片键列在单表且无别名时写成裸列名（`SELECT id FROM orders WHERE id > ? ORDER BY id`），不重复表名前缀；查询带了别名（`FROM orders o`）时保留别名（`o.id`），因为用户自己的 WHERE 已用该别名绑定列。长表名下这能显著缩短日志与下发语句，但查询语义与导出产物不变。
>
> 降级的全部触发点（命中即记一条 warn）：查询含 JOIN/派生表等复杂特性、无法从语句提取表名、检测不到可用分片键、分片只能切出一段。最后一种现在只剩 `MIN()==MAX()`（以及采样失败后回落成一段）——**字符串/UUID 主键已不再降级**，见下条。复合主键/唯一键一直是支持的，但只对首列切区间，其余列保持全范围，因此每个元组仍恰好覆盖一次；键选取过程可用 `--log-level debug` 看到（`using primary key for sharding columns=…`）。
>
> 分片边界是**采样**出来的，不再只是按 `MIN`/`MAX` 等宽切：先从 `INFORMATION_SCHEMA.TABLES` 读整表的 `TABLE_ROWS` 与 `AVG_ROW_LENGTH`，再用 `WHERE 键 > ? ORDER BY 键 LIMIT 1 OFFSET 每段行数-1` 逐段定位边界（边界走绑定参数，段行数直接内联为整数），因此稀疏键、倾斜键、CHAR/VARCHAR/UUID 这类非数值键都能切出等量的段。实测一张 100 万行、`id` 跨度 1…2 亿的稀疏表：等宽切出的 4 段是 200,000 / 0 / 0 / 800,000 行（两个 worker 全程空转，最慢段占全表 80%），采样切出的 8 段是 123,749×7 + 133,757 行。等宽仍然保留，且在两种情况下直接采用：`TABLE_ROWS × AVG_ROW_LENGTH < 256 MiB` 的稠密整数键（小表不值得为采样多跑查询，实测 `bench_lay` 20 万行的边界与等宽结果**完全一致**，代价只是多一条元数据查询），以及键值域密度可证地接近均匀时（值域跨度 ≤ 行数 × 3/2 时等宽与理想切分的偏差不超过 1.5 倍，判据用 `big.Rat` 精确算，`BIGINT` 跨度 2^63 也不会误判）。采样的全部成本可测：8 段需要 7 次探针查询，同一张稀疏表上端到端导出由 0.84 s 变为 0.90 s（3 次中位数，`--threads 4`），增量即探针开销，与一次全表扫描（0.128 s）同量级，且只在真正并行时发生。任何一步失败（统计缺失、权限不足、探针报错、取到 NULL）都记一条 WARN 并**原样回落**到等宽/单段行为，绝不因为采样而让导出失败或改变产物内容。
>
> 并行导出按分片序号顺序拼接结果，**不保证**与 `--query` 的全局行序一致；需要稳定全局顺序时使用单线程导出。分片边界使用精确整数/十进制运算，`BIGINT`/`DECIMAL` 超过 2^53 也不会丢行；每个分片有各自的一致性快照，分片之间不是同一时间点。带 `--query` 的 `WHERE` 过滤时边界仍按**整表**统计来采样，可能被过滤后的实际分布误导（只会不均，不会丢行或重复），需要精确均衡时用单线程导出或把键条件写成分段查询。
>
> **`--query` 点名的 schema 优先于 `-D`**：`-q "SELECT * FROM otherdb.tbl"` 时，分片键探测、`INFORMATION_SCHEMA` 统计、`MIN`/`MAX` 与边界采样全部打在 `otherdb.tbl` 上（information_schema 的过滤条件为 `TABLE_SCHEMA = COALESCE(NULLIF(?, ''), DATABASE())`，查询没点 schema 时参数为空串、仍解析为连接的库）。这一点必须整个链路一致：只让探测走别的库、统计与采样仍走连接的库时，若连接库里恰好有同名表，段边界会来自那张表的键空间，产物静默少行（v0.12.1 实测 8 行跨库表导出 `rows=0`、退出码 0）。日志与错误里的表名同样带库名（`table=otherdb.tbl`），产物仍只写裸表名。
>
> 分片数与线程数解耦：默认切 `min(2×threads, 64)` 段，由恰好 `threads` 个 worker 从共享游标**按序号领取**（段数多于线程数才有人一直有活干，收尾段不再拖尾）。因此 `--threads 4` 通常是 8 段 4 个 worker。**每个分片写自己的临时文件** `<output>.<pid>.<unix秒>.<段号>`（进程号＋秒级时间戳让同时指向同一目标的多个导出互不覆盖），全部 worker 写完后进入合并：按段号顺序把各分片拼进 `<output>.<pid>.<unix秒>.sum` 暂存文件——列头、各分片数据、footer 全部经过**同一个文件级压缩帧**，最后 `os.Rename` 原子改名成最终输出。这样选择文件而非单一 writer 的字节队列，是为了消除队头阻塞：流式方案下最终 writer 一旦落后（慢盘、前面的分片大），有界队列填满会让生产 worker 卡在下一次 emit、`rows.Next()` 停止、socket 空闲，从而误报 `no row arrived for this long`（scan stalled），并让 LB/NAT 掐断空闲连接报 MySQL `invalid connection`（packets.go）。每分片独立文件后，worker 只按磁盘速度写自己的文件，任何分片的快慢都不再牵连别的分片。代价是每个字节落盘两次（分片文件→sum 文件）、需要约两倍输出体积的空闲空间，且要等所有分片写完才能开始合并；中途失败会删掉所有临时文件与未完成输出。临时文件方案的磁盘开销是这次可靠性取舍的明确代价。段边界对产物内容的影响也有边界：DEL 与默认单行 SQL 布局下**任意边界组合都产出逐字节相同的文件**（实测 3 张表 × DEL/单行 SQL × `--threads 1/4/8` 共 18 组、外加 `--extended-insert` 的 `--threads 1` 3 组，与改动前的二进制 md5 全同），只有 `--extended-insert` 每个边界多一条 INSERT 头（实测 `bench_lay` `--threads 4` 多 192 B、`--threads 8` 多 384 B，即每边界一条 48 B 的头）。压缩仍是对完整字节流的**文件级单帧**（合并时统一压一次），故 DEL/SQL 在 `zstd`/`snappy` 下并行与单线程产物**逐字节一致**（合并拷贝刻意用显式 Read/Write 循环而非 `io.Copy`，避开编码器 `ReaderFrom` 造成的分帧差异）。每条 `shard export begin/completed` 与 `shard merge begin/done` 记录都带 `worker`（`0` 到 `threads-1`）与 `shard`（段序号），分片查询失败的错误信息以 `(worker N, SQL: ...)` 开头，汇总行带 `workers`——并行时出了问题可以直接定位到具体 worker；并行导入同样在错误记录上带 `thread` 编号。
>
> 失败时（分片报错、磁盘写满等）不保留半截产物：已写出的输出文件会被删除并记一条 `incomplete output file removed` 警告，其余分片立即解除阻塞。单线程导出同样如此——此前它只在报错信息里承认失败，磁盘上仍留着已经写出的部分（实测 20 万行表在第 20 万零一行被拒时留下 21 MB），现在两条路径统一为**要么完整、要么没有**。未安装信号处理器，`Ctrl-C` 仍会直接终止进程并留下一个不完整的输出文件，需要自行删除。

### 导出的一致性快照（`--snapshot-consistency`）

v0.45.0 起，导出**默认不执行任何隔离级别语句**。此前每条读连接建立后都会先发一遍引擎各自的一致性快照语句，现在必须由 `--snapshot-consistency` 显式要求：

| 引擎 | 默认（关） | `--snapshot-consistency` 打开后 |
|------|--------|------|
| `mysql` | 一条都不发 | `SET TRANSACTION ISOLATION LEVEL REPEATABLE READ` ＋ `START TRANSACTION WITH CONSISTENT SNAPSHOT` |
| `pg` / `gauss` | 一条都不发 | `BEGIN ISOLATION LEVEL REPEATABLE READ` |
| `dm` | 一条都不发 | `SET TRANSACTION ISOLATION LEVEL SERIALIZABLE` |

为什么默认关（下列数字均为 MariaDB 10.6.23 真库 `general_log` 与 `information_schema.innodb_trx` 实测，夹具 20,000 行表）：

- **单线程导出买不到任何东西**：取数就是一条 SELECT，快照在语句开始时就已由服务端固定。旧默认让一次 `--threads 1` 导出在服务端留下 4 条语句（`SET NAMES utf8mb4` ＋ 两条隔离语句 ＋ SELECT），新默认只剩 2 条。
- **代价是真实的**：那两条语句把事务一直开着，实测 `innodb_trx` 里那条只读事务的 `trx_started` 与整个运行同龄，而工具不发 `COMMIT`/`ROLLBACK`，它只在进程退出、连接关闭时隐式回滚。PostgreSQL 侧同理，且横跨整个导出的快照会阻 vacuum 回收死元组。
- **并行导出本来就没有跨分片的一致快照**：每个分片连接在自己的时刻取自己的快照（实测 `--threads 4` 的 9 个连接，快照起始时间相差约 6.7 ms），发不发都一样。

什么时候仍要打开：

- 服务端会话默认是 `READ COMMITTED`，而你要把这次运行的隔离级别钉成 `REPEATABLE READ`（dm 钉成 `SERIALIZABLE`）；
- 并行导出的分片边界是**采样**出来的（`SELECT k … WHERE k > ? ORDER BY k LIMIT 1 OFFSET n`，共 `分片数−1` 条，走主连接），打开后这些探针读同一个快照，边界更均衡。关闭时边界仍按「大于前一个边界」链式生成，取值域覆盖不变，**不会重复也不会漏行**，只可能让某一段偏空或偏满。

语句数与产物：打开后是 `2×(1+分片数)`（分片数 = `min(2×threads, 64)`），实测 `--threads 4` 为 18 条（服务端总语句 42 条 vs 关闭时 24 条），`--threads 32` 会到 130 条；开关与并发度都不影响产物字节——同一张表在开／关 × `--threads 1`／`4` 四种组合下的 DEL 产物均为 317,797 B 且逐字节相同。

### 流水线与内存控制

导出/导入内部是「读 goroutine → 缓冲 channel → 写 goroutine」的两段流水线（并行导入再加 N 个写 worker）。`--batch-size` 与 `--pipeline-buffer` 控制这条交接管道的**粒度**，从而**可预测地**影响峰值内存：

- 在途行数 ≈ `batch-size × (pipeline-buffer + 线程数)`，峰值内存 ≈ 在途行数 × 平均行字节。宽表/BLOB 大字段时，调小两者即可压低峰值。
- 这是**比例控制，不是字节硬上限**：Go 堆、数据库驱动的读缓冲（≈ `max_allowed_packet`）以及每条巨型 INSERT 的解析，都在本参数之外。因此**无法**用它对任意输入保证「进程 RSS ≤ 某值」。
- 需要进程级内存天花板时，用 Go 运行时软上限：`GOMEMLIMIT=6GiB imex import ...`（配合 `GOGC` 调整回收力度）。这才是真正约束 Go 进程占用的杠杆。
- 1 GiB 这个数字只是**报价线**，不是夹紧值：导入侧算出 `深度 × 单批字节预算` 若可能超过它，就记一条 `warn` 把 `requested`/`batch_bytes`/`queued_bytes`/`envelope_bytes` 和出路一起写进日志，然后照给定深度跑。测试床按 OceanBase V4.x 默认的 `max_allowed_packet=16M`（预算 `batch_bytes=15099494`）时，实测深度 **71 静默、72 起出声**（`queued_bytes=1087163568`），深度 1024 记 `requested=1024 batch_bytes=15099494 queued_bytes=15461881856 envelope_bytes=1073741824`。200,688,900 B / 100,000 行的 DEL 文件在 `--threads 32` 下重复多轮：深度 1024 峰值 RSS **76,616–152,040 KB**、3.78–5.07 s，深度 10 为 **122,740–149,412 KB**、4.45–4.83 s——两组重叠，说明预算收窄到 15 MB 之后峰值内存由数据本身与 worker 数量决定，深度不再是主要变量；128 MB 床上的旧对照（1024 → 最高 292,356 KB、上一轮的 280,288 KB / 下调后 112,584 KB）随下调逻辑一并失效，不再引用。导出侧的交接队列（`internal/export/exporter.go:319`）历来只按批数定深、没有字节包络，按同一原则保持"给定多少就多用多少"，本轮只补文档不改代码。
- 生效范围：`--batch-size/--pipeline-buffer` 作用于**单线程导出**、**单线程与并行导入**；**并行导出**是分片内同步流式 `scan→write`，内存几乎不随数据量增长，不受这两个参数影响，因此 `export --threads>1` 时**显式**给出这两个选项中的任一个就是用法错误（退出码 2，报错文案直接说明该选项在并行路径上不改变任何东西、并给出两条出路：去掉它或改 `--threads 1`）——只判断"有没有显式传"，不判断值是否等于默认值，所以 `--threads 8 --batch-size 50000` 这种看起来被采纳、实际无效的组合再也不会静默通过；`--threads 1` 或干脆不给 `--threads` 时两者照旧生效，`import` 侧不受此限制（并行导入真的读这两个值）。直接驱动库（手工构造 `ExportConfig`）的调用方不走 CLI 校验，仍会在确实按分片并行、且改动过任一项时收到一条 `parallel export ignores pipeline options` 的 info。SQL 导入会把单条语句一次性解析，默认布局下一条语句就是一行，规模由行本身决定；只有 `--extended-insert` 导出的文件才由 `--statement-size` 约束单条语句的大小。

### 导入攒批的硬上限与可选压低

导出侧默认**每行一条 INSERT**（只有 `--extended-insert` 才按 `--statement-size` 的**字节**预算合并），而导入侧把语句拆成行后按**行数**（`--batch-size`）重新攒批——攒批因此只发生在导入侧，实测两种布局打给服务端的语句完全相同（20,000 行、`--batch-size 1000`：单行文件 20,000 条语句与合并文件 1 条语句都只产生 20 条服务端 INSERT）。按字节和按行数并不对称：宽表或含大字段的表，几百行就可能在导入侧拼出一个超过服务端 `max_allowed_packet` 的包，在事务中途报 `error 1153 (Packet for query is too large)`。因此导入攒批额外受两道协议层上限约束，与 `--batch-size` 取最小值生效：

- **字节上限**：首次攒批前读取目标库 `SHOW VARIABLES LIKE 'max_allowed_packet'`，每批预算取该值的 9/10，**不再另设下限**；读不到（权限受限或代理屏蔽 `SHOW VARIABLES`）时按 4 MiB 保守值并打印告警。字节按值的实际宽度估算——字符串/二进制按含转义后的宽度精确计，其余标量按其最宽文本形式界定。行数或字节任一触顶即提交一批；单行自身就超过预算时独立成批（一行无法再拆分，不丢弃）。此前这里还有一条 64 KiB 下限，它会把预算抬过服务端自己刚说出的值：实测把本机 `max_allowed_packet` 降到 `40000`（生效 39936）并配 `--batch-size 20480`（让字节而非行数决定批次），旧实现算出 `batch_bytes=65536`，5,000 行的文件退出 1、`Error 1153 (08S01): Got a packet bigger than 'max_allowed_packet' bytes`、`failed=2870`、**0 行落库**，而记录还把决定者写成 `limiting_factor=max_allowed_packet`——下限才是越界的那个数；去掉下限后同一条命令为 `batch_bytes=35942`、退出 0、5,000 行全部落库。
- **占位符上限**：MySQL 预处理语句的参数个数是 2 字节无符号整数，故 `行数 × 列数 ≤ 65535`。超出时自动下调有效批大小并打印一次告警（例如 2000 列的表，批大小被压到 32 行）。这条上限是协议事实，压的是行数而不是把某个用户选项换算成另一个用户选项。
- **驱动侧插值上限**：字节预算原本只看服务端 `max_allowed_packet`，但 go-sql-driver/mysql 在客户端插值时还有一道自己的闸门——语句长度超过驱动的 `MaxAllowedPacket`（默认 64 MiB，连接串里看不到）就返回 `driver.ErrSkip`，`database/sql` 随即静默退回服务端预处理语句（长数据分块下发）。这不是失败，只是更慢：实测同一份 80 MiB 数据，插值路径 1.195 s、预处理路径 2.078 s。因此默认预算取 `min(服务端预算, 64 MiB × 9/10)`；**显式给出的更大数字不改写**，只记一条 `warn` 说明这些语句会退回预处理路径。谁在决定是看得见的：测试床按 OceanBase V4.x 的默认 `max_allowed_packet=16M` 时记 `batch_bytes=15099494 limiting_factor=max_allowed_packet`（驱动上限根本轮不到），把服务端调到 67,108,864 B 仍是 `max_allowed_packet`（预算恰等于 60,397,977），再高一档到 67,109,888 B 就改记 `limiting_factor=driver_packet_cap`；此前 128 MB 的床上记的是 `batch_bytes=60397977 limiting_factor=driver_packet_cap`。

这两道上限只影响导入侧自己构造的批，不改变文件内容。想主动把批次切小（例如把一次导入的压力分给多个较小的包，或在代理/网关上有更严的单包限制），`--statement-size` 就是为此而设的第三道**可选**上限：它取「给定字节数」与上面那条 `max_allowed_packet` 预算的**较小值**，因此只会压低、永远不会抬高（抬高的话一批就可能在服务端中途触发 `error 1153`）；给的值再小也按给定值执行，因为显式的数字是有意选择，而这里已没有一条下限会反过来改写它。它与导出侧同名选项语义不同——导出侧是合并语句的预算、默认 8 MiB 且不接受 `0`，导入侧是可选上限、默认 `0` 表示不额外压低。单线程与并行导入、DEL/SQL/Parquet 三种输入格式走的是同一处预算解析，实测都生效（`--threads 4` 与 SQL、Parquet 文件同样是 1→7 条）。实测（本地 MariaDB，测试床按 **OceanBase V4.x 默认的 `max_allowed_packet=16M`** → 预算 15,099,494 B；424,882 B / 2,048 行 × 约 207 B 的 DEL 文件；`--batch-size 20480` 使行数不触顶，只看字节；以目标库 `Com_insert` 全局计数差）：不加该选项服务端收到 **1** 条 INSERT（`limiting_factor=max_allowed_packet`）；`--statement-size 65536` 为 **7** 条（`--threads 4`、SQL 输入、Parquet 输入同样各 7 条）；`--statement-size 1024` 为 **410** 条（约 5 行/批，1024 B 装不下 207 B 的 6 行；上一轮那 342 条是另一份更窄的 fixture，差异来自行宽而非床）；`--statement-size 268435456`（高于服务端预算）仍是 **1** 条并记 `batch_bytes=15099494 limiting_factor=max_allowed_packet`——数字再大也抬不高预算。四种落库行数与 `CRC32` 校验和完全一致（2048 / 4463837020299）。每次运行解析一次，记一条 `import batch byte cap resolved max_allowed_packet=… batch_bytes=… statement_size=… limiting_factor=…`。

- **PostgreSQL 侧的同类上限**：pg 没有 `max_allowed_packet` 这样的会话可见变量，所以该引擎交出的是协议级的 1 GiB 单消息上限（`PacketCeiling()`），真正钳住攒批的是 `v0.50.0` 补上的**驱动侧 64 MiB 批量语句上限**（`DriverStatementCap()`）——批预算取它的 9/10，日志里记 `limiting_factor=batch_statement_cap`；`--statement-size` 给得更小时决定者改记 `statement_size`。此前 pg 的攒批只受协议上限约束，一条批量语句可以长到接近 1 GiB 才在服务端撞墙。队列深度的内存包络（`--pipeline-buffer` × 批预算超过 1 GiB 时打印一次告警）两引擎同一条代码路径，MySQL 侧的文案与行为一字未改。

### DEL 读取路径的开销

DEL 导入的 CPU 主要在两处：**记录分帧**（按 `--row-del` 找行边界，要处理引号内的分隔符）和**字段解析**（拆列、去引号、还原转义）。读取路径按"每个值只拷贝一次"设计：

- 定界符在建立 reader 时各转一次 `[]byte` 并预置首字节，逐位置比较是定长比较，不在每字节的循环里重复转换字符串
- 行切片直接引用读缓冲，不先物化成整行 `string`
- 没有被转义的字段从行切片一次生成值；含双写引号或反斜杠转义的字段才走拼装缓冲，`fields`/`quoted`/拼装缓冲在同一 reader 内跨行复用
- 字段值类型保持 `string`：改成 `[]byte` 不会减少分配（装箱进 `driver.Value` 时切片头比字符串头更宽），还会改变预处理语句的字符集语义

单线程导入时这条路径与数据库写入串在一起，因此它变快之后 `--threads` 才有意义：实测 50 万行 × 11 列（DEL 125 MB）在 `--threads 1` 下墙钟 6.81s→5.70s、进程 CPU 时间 8.02s→3.76s，`--threads 4` 从 5.61s 降到 3.64s，即 t1→t4 的加速比由 1.21× 提升到 1.87×；再往上加线程时瓶颈转到数据库写入侧。微基准与差分测试见 `internal/import/del_reader_bench_test.go`、`internal/import/del_reader_equiv_test.go`。

> 单条记录仍然一次性驻留内存（巨型行如此，SQL 格式的巨型语句也如此），进程级天花板请用 `GOMEMLIMIT`。

### 优化器 Hint（`--query`）

`--query` 完整保留 SQL 中的优化器 hint，可用于控制 OceanBase / MySQL 的执行计划：

```bash
# OceanBase 并行 hint（放在 SELECT 之前）
imex export -h 127.0.0.1 -u root -p password -D mydb \
  -o /backup/users.del \
  --threads 4 \
  -q "/*+ parallel(8) */ SELECT id, name FROM users"

# hint 写在 SELECT 之后同样支持
imex export -h 127.0.0.1 -u root -p password -D mydb \
  -o /backup/orders.del \
  -q "SELECT /*+ INDEX(orders idx_status) */ * FROM orders WHERE status='active'"
```

单线程直接原样执行 `--query`，hint 天然保留；并行导出为注入分片条件会解析重写 SQL，重写前剥离语句最前面的 `/*+ ... */` hint，注入分片条件后再拼回，确保下发给数据库的分片查询（含分片键探测语句）仍携带 hint。

### 并行导入

```bash
# 4线程并行导入
imex import -h 127.0.0.1 -u root -p password -D mydb \
  -i /backup/users.del \
  --threads 4 \
  -t users
```

> 断线重放窗口是**进程级**的：每个 worker 保留「未提交批次」的值以便连接掉线后重放，历史上这个上限是每 worker 64 MiB，于是 `--threads 4` 实际可能留住 4×64 MiB（实测 4 线程宽行导入峰值 RSS 208 MB，几乎全是重放缓冲）。现在 64 MiB 是**总预算**，按 `--threads` 均分给各 worker（4 线程各 16 MiB、8 线程各 8 MiB），`--threads>8` 时改为各自保底 8 MiB——下限存在是因为再小就会比单批语句的常见宽度还窄，字节上限会批批触发、`--commit-count` 就此变成死选项；也就是说重放内存随线程数增长到 8 MiB×线程数封顶，`--threads 256` 最坏 2 GiB，仍只有旧语义（256×64 MiB = 16 GiB）的 1/8。窄行不受影响：行数上限（`--commit-count`）先触发，实测 100 万行窄表 4 线程导入的峰值 RSS 改动前后同为 28–29 MB。

### 列映射导入

```bash
# 方式1：位置映射（文件3列 → 表的name,age,email列）
imex import -h 127.0.0.1 -u root -p password -D mydb \
  -i /backup/data.del \
  --columns "name,age,email" \
  --header=off \
  -t users

# 方式2：名称映射（显式指定文件列到表列的映射）
imex import -h 127.0.0.1 -u root -p password -D mydb \
  -i /backup/data.del \
  --columns "user_name=name,user_age=age,user_email=email" \
  -t users
```

### 无包裹符模式

```bash
# 导出无包裹符文件（纯分隔符）
imex export -h 127.0.0.1 -u root -p password -D mydb \
  -o /backup/users.tsv \
  --col-del "," --char-del '' \
  -q "SELECT * FROM users"

# 文件内容示例：
# name,age,email
# 张三,25,zhang@example.com
# 李四,30,li@example.com

# 导入无包裹符文件
imex import -h 127.0.0.1 -u root -p password -D mydb \
  -i /backup/users.tsv \
  --char-del '' \
  -t users
```

> **注意**：无包裹符时空字段没有额外信息可依赖，`NULL` 与空字符串 `''` 会写成同一个空字段，回读一律按 `NULL` 处理（实测：源表里为空串的列，导入后变成 `NULL`）。需要区分二者时必须保留字符串定界符。

### 云环境连接加固

在云上（LB/NAT 网关、SNAT 空闲超时等），长时间没有网络往返的 TCP 连接可能被中间设备静默回收，工具在读写时会得到 `broken pipe` / `connection reset` / `invalid connection` / `gone away` 等瞬断错误。三个层面同时加固：

- **驱动层 socket 超时**（go-sql-driver 的 `timeout`/`readTimeout`/`writeTimeout` 三个字段）：`--connect-timeout`（默认 5s）、`--socket-read-timeout`/`--socket-write-timeout`（默认 300s）。这三个参数以 DSN 字段（`timeout` / `readTimeout` / `writeTimeout`）形式传入 go-sql-driver，作用于**每次 socket 读/写**；由于是 DSN 级参数，`--session-var` 无法覆盖（同名会被拒绝）。
- **连接池 TTL**：导入连接池（主连接与每个并行 worker）设置 `SetConnMaxIdleTime(1m)` + `SetConnMaxLifetime(5m)`，让连接在 LB 空闲阈值前主动老化重建；并行 worker 另设 `SetMaxOpenConns(1)`。导出连接池**不**做老化（`ConnMaxIdleTime=0`、`ConnMaxLifetime=0`）：它用裸 `START TRANSACTION ... WITH CONSISTENT SNAPSHOT` 建立快照，连接在语句之间会归还空闲池，一旦被当作空闲连接关闭，快照就被静默回滚、后续读取失去一致性。
- **事务空闲提交**：导入的写入端（单线程管线与每个并行 worker）在 30s 内没有收到新批次时，主动 `COMMIT` 当前已写入的部分事务并开启下一个，缩短未提交窗口和重放集合；`--commit-count` 到期或重放缓冲达到 64 MiB 字节预算时同样提交。
- **瞬断自动重试**：对 `driver.ErrBadConn` / `invalid connection` / `io.EOF` / 网络超时 / `broken pipe` / `connection reset` / `server has gone away`(2006) / `lost connection`(2013) 等连接级错误，默认最多 3 次尝试，指数退避约 1s→2s（上限 4s，带 20% 向下抖动，避免多个 worker 同时重连）。重连后**先回放当前事务内所有已执行但未提交的批次，再重试失败批次**——连接断开时 MySQL 已回滚整个事务，只重试单批会静默丢掉同事务中先前的行。回放缓冲同时受 `--commit-count`（1000 行）与 64 MiB 字节预算约束，任一触顶即提交，避免宽 BLOB/TEXT 行撑爆内存。`COMMIT` 本身不重试（响应丢失时无法判断是否已生效，重放可能重复写入），直接报错。`context.Canceled`、语法/约束类错误以及 `1213` 死锁 / `1205` 锁等待超时不重试。 能挺过的停机窗口是**有量值的**：三次尝试之间只有两次退避（1s、2s，各带最多 20% 向下抖动），所以**从第一次失败到放弃实测约 2.4–3 秒**（`-P 3399` 无人听那次整跑 2.675 s），目标库重启或 LB 切换只要在这个窗口内恢复，本次运行就自行接上，超过则整跑失败、退出 1；两个退避参数是编译期常量，**不做成选项**——每次重试都要回放未提交事务，窗口越长重复写入的风险面越大。实测：停 1.5 s 后拉起的一次 10 万行并行导入 exit 0、8 条 retrying、最高只到 attempt 2、落库 10 万行且不重不漏。 同一条判据也管住**开局建连的那次 ping**（`common.PingWithRetry`，导出与导入共用）：以前是两个构造器里各写一遍的 `for i := 0; i < 3`，不看错误性质，于是密码写错（1045）、库不存在（1049）、`--session-var` 写了服务端不认识的变量（1193）都要跑满三次尝试、固定等 6.0 s，末条还写成 `failed to ping database after 3 attempts`，把服务端给的真实原因挤到句尾。现在永久拒绝一次即返回（实测 5–6 ms）、文案按实际尝试次数写（`after 1 attempt`），连接级故障照旧重试到三次，而 `database ping failed, retrying` 只在还有重试时出现（三次尝试配两条告警，最后一次失败不再谎称 retrying）。上面那些 `2006`/`2013` 一类的服务端错误码表属于 MySQL 方言（`internal/backend/dberr_mysql.go`，132 轮自 `internal/common` 下沉），由连接建立时选出的方言以函数值交给重试层；`--engine pg` 自 134 轮起也有一张 SQLSTATE 表（`internal/backend/dberr_postgres.go`）：`08001`/`08003`/`08006`/`08P01`/`53300`/`57P01`/`57P02`/`57P03`/`57P05` 判为瞬态，`08007`（提交结果未知）、`08004`（服务端拒绝建连）、`57P04`（库被删）、`58030`（服务端 I/O）、`57014`/`40001`/`40P01`（取消与并发争用）以及 `28xxx`（认证）刻意不重试——理由与 MySQL 侧 `1213`/`1205` 相同：盲目重放可能重复写入。实测：`ALTER ROLE … CONNECTION LIMIT 2` 下第三条连接报 `SQLSTATE 53300`，旧行为 1 次尝试 0.01 s 失败，新行为 3 次尝试 2.68 s 后失败；导入 50 万行途中 `pg_terminate_backend` 回报 `SQLSTATE 57P01`，旧行为退出 1（27.9 万行已落库），新行为重连回放后 3.011 s 完成 50 万行、退出 0。

对导出而言，主连接与分片连接都保留 `SetConnMaxLifetime(0)` 且 `SetConnMaxIdleTime(0)`（不因 TTL 关闭：`--snapshot-consistency` 打开时，带快照的连接在语句之间会回到空闲池，老化它等于静默回滚快照）；读写超时对每条连接独立生效，长时间零字节的响应（如大 result set 起始阶段）会命中 `socket-read-timeout`，请按需调大。

正因为导出的连接不做老化，"读完就放"成了它唯一的释放时机：并行导出的每个分片在自己的行全部读完后立刻结束快照（`--snapshot-consistency` 打开时才有快照可结束）并关闭该分片连接，之后才把剩余字节交给按序写出的那个 goroutine。反过来说，先前完成的分片不会一边占着连接和快照、一边等前面的分片腾出写出位置——云 LB/NAT 回收的空闲 socket 正是打在这种"不再产出任何数据、却仍打开"的连接上。导入侧不需要对应措施：并行 worker 由单个读取 goroutine 经共享队列动态派工，拿不到活就提交、关闭自己的连接后退出（实测 `--threads 5` 全程恰 6 条连接，结束时全部消失）。

### 参数边界校验

所有参数校验前置到真正读写文件/连库之前，越界或冲突一律以用法错误退出（退出码 `2`，判定口径见需求文档 3.3.4），不会留下半成品文件或副作用。主要边界：

| 选项 | 合法范围 | 越界行为 |
|------|----------|----------|
| `--port` | 每个端口 `1`–`65535`；逗号分隔时端口数只能是 1 或主机数 | `invalid --port`，退出码 2 |
| `--threads` | `1`–`256`（每任务一条物理连接+协程，防止打爆 FD/`max_connections`） | `invalid --threads`，退出码 2；静态范围之外的代价在连上库之后出声：worker 数 + 1 超过 `@@max_connections` 记 `warn`（`workers exceed the server connection limit…`），并行导入的重放缓冲按 worker 各自计算、总量超过进程预算时记 `warn`（`parallel import replay window scales with threads`），两条都在任何数据移动之前 |
| `--statement-size`（导出） | `>0` 且 ≤ `268435456`（256MiB，防止 SQL writer 拼接到 OOM） | `invalid --statement-size`，退出码 2 |
| `--statement-size`（导入） | `0`–`268435456`（`0`=不额外压低，只按 `max_allowed_packet` 预算；该值只能压低预算、不能抬高） | `invalid --statement-size %d: must be between 0 and 268435456 (0 means no extra cap)`，退出码 2；默认预算还按驱动侧 64 MiB 客户端插值上限钳到 `60397977` 字节（`limiting_factor=driver_packet_cap`）——这只在服务端值**大于** 67,108,864 B（64 MiB）时发生，按 OB V4.x 默认 16M 的床上是 `batch_bytes=15099494 limiting_factor=max_allowed_packet`；显式给出更大的数字不改写、只记 `warn` |
| `--batch-size` | `1`–`100000`（读→写交接每批行数） | `invalid --batch-size`，退出码 2；`export` 里与 `--threads>1` 同时显式给出也是用法错误，退出码 2 |
| `--pipeline-buffer` | `0`–`1024`（交接队列深度，批数；`0`=同步交接） | `invalid --pipeline-buffer`，退出码 2；`export` 里与 `--threads>1` 同时显式给出也是用法错误，退出码 2；`import` 侧深度 × 单批字节预算可能超过 1 GiB 时**不改深度**，只在数据移动前记 `warn`（`the hand-off queue may retain more than the memory envelope, importing at the configured depth`，实测 `requested=1024 batch_bytes=15099494 queued_bytes=15461881856 envelope_bytes=1073741824`，运行仍按深度 1024；床上预算为 15,099,494 B 时深度 71 及以下完全不记这条）；库调用方传入的负值按 `0`（同步交接）处理，不再让 `make` 因负容量崩溃 |
| `--connect-timeout` / `--socket-read-timeout` / `--socket-write-timeout` | 均 `>0` | 退出码 2 |
| `--progress-interval` | `>0` 且 `≥100ms`（定时进度日志间隔；`0` 不是"关闭进度"，进度记录没有关闭开关）| `invalid --progress-interval`，退出码 2：0 与负值报 `must be > 0`，`10ms`/`1ms` 报 `must be >= 100ms`（2026-10-30 由 10ms 提到 100ms：实测 200,000 行导入分 200 批、发送段 1.391 s，约 7 ms 一批，10ms 的下限会让进度行跟着批次走；`1ns` 在过去还是合法值时，一次 6400 行导出打出 1355 条进度、日志 175,557 字节）|
| `--commit-count` | `≥1` | `invalid --commit-count`，退出码 2 |
| `--skip-count` / `--row-count` | `≥0`（`row-count=0` 表示无限制） | 退出码 2 |
| `--log-level` | `debug`/`info`/`warn`/`error`（大小写与首尾空格容错） | `invalid --log-level`，退出码 2（此前非法值会被静默降级为 info） |
| `--log-format` / `IMEX_LOG_FORMAT` | `console`（默认）/ `text`；**两者同时给出时由 env 覆盖**（与其余 `IMEX_*` 开关一致：env 是覆盖，不是补默认值） | `invalid --log-format`，退出码 2（此前非法取值静默回落默认布局） |
| `--format` / `--mode` | 各自枚举白名单 | 退出码 2 |
| `--default-charset` | 字符集白名单；非 `utf8mb4` 不可用于 `parquet`；`gbk`/`gb18030` 不可用于 `sql`（按字节转义不安全） | `invalid --default-charset` / 格式冲突，退出码 2 |
| `--blob-encoding` 非法值 | 只接受 `auto`/`hex`/`raw` 三值（原两个互斥开关已合并为单选项，不再有互斥错误） | `invalid --blob-encoding "x": must be one of auto/hex/raw`，退出码 2 |
| `--char-del` `--col-del` `--row-del` `--escape` `--timestamp-fmt` `--date-fmt` `--header` | 仅 `--format del` 生效（SQL/Parquet 写端不使用这些修饰） | `--xxx can only be used with --format del`，退出码 2 |
| DEL 分隔符两两同值（`--col-del`/`--row-del`/`--char-del`/`--escape`）| 五对组合必须互不相同：列=行、字符=列、字符=行、转义=列、转义=行；`--escape` 与 `--char-del` 同值**合法**（默认 `"` 即双写转义），空 `--char-del`（`''`）免除字符相关项、空 `--escape`（`''`）免除转义相关项；判定按固定顺序（char、col、row、escape）取第一条冲突 | `invalid --col-del ",": it is the same as --row-del, which makes the file layout ambiguous`，退出码 2。此前这类组合被接受：实测 200 行导出用 `--col-del , --row-del ,` 得到 14,501 B、**0 个行分隔符**、402 个逗号的文件，用同样参数回读时读出 401 行、**落库 0 行**（全部失败）却只报 `import aborted`|
| `--shard-key`（导出）指向的列 | 显式给出的分片键必须存在于目标表，但**校验只发生在并行路径**；自动检测失败仍回落单线程。`--threads 1` 或并行请求回落到单线程时，这个值既不被读取也不被校验，运行改记 `warn`（`single-threaded export ignores --shard-key`，带 `shard_key`/`threads`/`fallback`/`hint`），配置记录在写时就已确定用不上的场合（`--threads 1`）追加 `shard_key_ignored=true`；退出码仍为 0，产物与不带该选项逐字节一致 | `invalid --shard-key "nosuchcol" for table "t": <原因>`，退出码 2（并行路径；此前只记一条 `warn` 并按单线程跑完、报告成功）|
| `--blob-encoding` + `--format parquet` | Parquet 二进制列原生按 `binary` 存储，该选项不改变输出 | `--blob-encoding cannot be used with --format parquet`，退出码 2 |
| `--compress` | `none`/`snappy`/`zstd` 三选一，三种格式都接受：DEL/SQL 为文件级帧、Parquet 为页 codec（导入时 Parquet 接受但忽略） | 非法值 `invalid --compress "gzip": must be one of none/snappy/zstd`，退出码 2。旧的 `--parquet-compression` 已移除，传入为未知选项 |
| `encrypt` 的位置参数 | 恰好 1 个（密码明文） | `imex encrypt accepts 1 argument(s), received N`，退出码 2 |

关联校验：`--statement-size`/`--extended-insert` 仅对 `--format sql` 生效（`--create`/`--no-data` 已随「SQL 导出只导数据」一并删除，不再登记，传入即为未知选项）（这一串是导出侧的 SQL 专属校验；导入侧的 `--statement-size` 与格式无关，DEL/SQL/Parquet 三种输入都生效），`--char-del`/`--col-del`/`--row-del`/`--escape`/`--timestamp-fmt`/`--date-fmt`/`--header` 仅对 `--format del` 生效，显式传入且格式不符时一律报错而非静默忽略；`--blob-encoding` 对 SQL 与 DEL 有效，与 `--format parquet` 组合时同样报错（Parquet 二进制列已是原生 binary，该选项无意义）；`--mode` 的三个合法值为 `insert`/`insert_update`/`replace`（历史上的 `create` 已整体移除，传入即 `invalid --mode "create"`，退出 2）；导出侧 `-q` 必填，`-q @文件` 从文件读取 SQL（文件不存在、内容为空或 `@` 后缺路径均为用法错误，退出码 2）。这三类判据、报错文案、`--help` 里追加的范围标记（`(only with --format del)` / `(only with --format sql)` / `(not with --format parquet)`）以及配置回显要打印的字段集合，全部由 `internal/config/formatscope.go` 这一张登记表产出，因此不会出现帮助文本说能用、运行时却报错，或反过来回显了一堆被忽略的字段的读感；新增一个格式专属选项只需在表里加一行。另有一类**按执行路径判定**的越界：`export --threads>1` 时显式给出 `--batch-size` 或 `--pipeline-buffer` 即为用法错误（退出码 2），因为它对分片流式路径不改变任何输出；该校验排在 `--threads`→`--batch-size`→`--pipeline-buffer` 的顺序里，因此非法的 `--threads` 或非法的选项值仍先于冲突报出。另有两类**跨选项 / 跨服务器**的判定：DEL 的四个文本修饰 `--char-del`/`--col-del`/`--row-del`/`--escape` 之间必须互不相同（例外只有 `--escape` 与 `--char-del` 同值，即默认的双写转义；空的 `--char-del`、空的 `--escape` 各自免除相关项），同值写出的文件无法回读，因此按 char→col→row→escape 的固定顺序取第一条冲突报用法错误（退出码 2），同一条组合在导出与导入两侧判定一致；`--threads` 与目标库 `@@max_connections`、并行导入重放缓冲总量的关系则不是范围能表达的，连上库之后各记一条 `warn`（见上表）。SSL/TLS 选项已移除，`--ssl-*` 现为未知选项（退出码 2）。OceanBase 租户选项 `--tenant` 已移除（见下节）；`--strip-lzeros` 与 `--dec-pt`（数值列始终输出 MySQL wire text，小数点恒为 `.`）亦已移除。早期的 `--codepage` 已移除——它只描述文件码页且对二进制列有损；连接/文件字符集改由 mysqldump 惯用法的 `--default-charset` 掌管，二进制列的字符集安全由 `--blob-encoding`（`auto` 在非 utf8mb4 下自动开启 hex）保证（见上文"字符集与二进制编码"）。

### OceanBase 租户连接

OceanBase 的租户通过**用户名**指定，OBProxy 在握手认证阶段据此路由，支持 `user@tenant`、`user@tenant#cluster` 等形式：

```bash
imex export -h oceanbase-host -u 'root@my_tenant#obcluster' -p password -D mydb \
  -o /backup/users.del \
  -q "SELECT * FROM users"
```

### 自定义分隔符

```bash
# 使用十六进制分隔符（制表符 0x09）
imex export -h 127.0.0.1 -u root -p password -D mydb \
  -o /backup/users.tsv \
  --col-del 0x09 --char-del '' \
  -q "SELECT * FROM users"

# 使用多字节分隔符
imex export -h 127.0.0.1 -u root -p password -D mydb \
  -o /backup/users.del \
  --col-del "||" --row-del "\r\n" \
  -q "SELECT * FROM users"
```

### 批量导入控制

```bash
# 跳过前 1 行数据，导入 1000 行，每 100 行提交一次
imex import -h 127.0.0.1 -u root -p password -D mydb \
  -i /backup/users.del \
  --skip-count 1 --row-count 1000 --commit-count 100 \
  -t users
```

> `--commit-count` 的默认值 `1000` 是量出来的、不是猜的：本轮把它与拐点候选 `20000` 在本地 MariaDB 上对跑（每组 3 次取中位数，落库行数每次都是 100 万）——1M 行窄表 `--threads 4`：1000 → 3.56 s（3.50/3.56/3.79），20000 → 3.66 s（3.66/3.71/3.49）；1M 行平均 168 B 的表 `--threads 1`：1000 → 8.52 s（8.52/9.04/8.46），20000 → 8.47 s（8.19/8.47/8.48）。两侧中位数之差 ≤ 0.1 s、小于同组内 ±0.6 s 的抖动，即加大提交窗口在这台机器上不构成拐点，因此**保持默认 1000**（更大的窗口只会拉长掉线重放的范围）。真正影响重放内存的是那条字节上限（见上节），它现在按 worker 均分。

### 日志文件

```bash
# 导出：命令行日志只写文件，终端不打印
imex export -h 127.0.0.1 -u root -p password -D mydb \
  -o /backup/users.del \
  -m /var/log/imex_export.log \
  -q "SELECT * FROM users"
```

导出/导入的运行日志同时打印**行数**与**文件字节数**，行数据全部来自服务端/驱动的真实反馈：导出侧行数按**实际写入文件的行数**统计；导入侧 `read` 按**进入写入管道的文件行数**统计（不含 `--skip-count` 跳过与被 `--row-count` 截断的行），并按每批的 `RowsAffected` 拆成互斥的 `inserted` / `updated` / `unchanged` 三个计数（`insert_update` 模式下一条新行贡献 1、一条被实际改动的已存在行贡献 2、一条写入相同值的行贡献 0，因此 `updated = max(0, affected - rows)`、`unchanged = max(0, rows - affected)`、`inserted = rows - updated - unchanged`，三者之和恒等于该批行数）；`insert`/`replace` 模式的 affected 恒等于行数，全部计入 `inserted`——`replace` 是先把目标表清空再插入，所以文件里每一行都是新插入。批次执行失败的行计入 `failed`。导入、导出均每隔 `--progress-interval`（默认 **5 秒**）打印一次进度：`rate` 是**自开始以来的总速率**（已处理 ÷ 已用时长，平滑，反映整体快慢），`interval_rate` 是**上一个进度点到这一个进度点之间的区间速率**（两次快照之差，反映此刻吞吐与抖动；两者无倍率关系，长跑时看 `interval_rate` 判断当前快不快、看 `rate` 判断整体多少），另打印已处理条数与 `elapsed`。所有耗时字段（进度里的 `elapsed` 与汇总里的 `duration`）固定以**秒**为单位、保留**三位小数**（`842ms` 写成 `0.842s`、90 秒写成 `90.000s`），不再随量级在 `ms`/`s`/`m` 之间切换，跨记录可以直接相减比较。结束日志打印总条数、`bytes`、`duration` 与总速率；运行中止时打印 `import aborted` 汇总（含 `failed`）。**汇总恒为本次运行的最后一条记录**：写汇总之前先停掉进度计时器，而停止会等待正在写的那条进度落笔，因此不会再出现 `completed` 之后跟一条 `progress` 的读感。反过来说，**运行时长不足一个间隔时一条进度也不会打印**：首个计时点要等满一个间隔才触发，停止只等在写的那条记录、不空等剩余间隔，所以一个 3 行的小表 6 ms 就结束，日志里只有横幅、配置与汇总（实测），把间隔调成 `200ms` 后同一类长跑（100 万行）则每 200 ms 一条、共 29 条进度，最后一条仍是 `export completed`。

**阶段计时**：汇总里的 `duration` 不再是一个笼统总数。单线程导出拆成 `connect`（拨号 + ping，`--snapshot-consistency` 打开时还含一致性快照，在 `Export` 之前发生，故不计入 `duration`）、`setup`、`first_row`（发起查询到第一行返回，含建文件与写表头——大表的 filesort、锁等待、冷缓冲池都在这里现形）、`write`（第一行到写最后一行）、`finish`（footer + close，parquet 的末段编码也在这一段）；这四段相加即为 `duration`（毫秒取整）。单线程导入拆成 `connect`、`setup`、`header`（打开文件到解析完表头）、`read`（读文件并解析，不含等队列）、`send`（执行 INSERT）、`wait_empty`（写侧等数据）、`wait_full`（读侧等空位）：`read+wait_full` 是读协程的视角、`send+wait_empty` 是写侧的视角，两组各自接近 `duration`，**不能四段相加**。并行导出的每个分片记 `rows`/`duration`/`rate`，并行导入的每个 worker 同样记 `rows`/`duration`/`rate`。实测 20 万行 DEL：导出 `duration=0.160s connect=0.001s setup=0.000s first_row=0.004s write=0.152s finish=0.003s`；导入 `duration=1.875s read=0.409s send=1.391s wait_full=1.364s wait_empty=0.002s`（读侧 `0.409+1.364≈1.77s`，写侧 `1.391+0.002≈1.39s`）。

三个阈值告警只在异常时出现，健康运行一行都不多：`export scan stalled`（扫描连续 **10 秒**取不到行，每 64 行读一次时钟；实测把 `SLEEP(12)` 夹在第 500 行得到 `gap=12.000s` 且这 12 秒记为 `write` 而不是 `first_row`）、`slow insert batch`（**单批**超过 **5 秒**，带 `rows`/`bytes`/`duration`；实测触发器每行 `SLEEP(0.002)`、`--batch-size 5000` 记 `duration=10.430s`，而同样的数据用默认 `--batch-size 1000` 分成 5 批各约 2 秒就不告警）、`slow commit`（单次提交超过 **5 秒**，带 `session`/`rows`/`duration`）。

版本横幅（`imex starting`，含 version/build_time/git_commit/go_version/command）始终作为运行的**首行**日志输出，随后是配置参数快照（`export/import config`，由 `NewExporter`/`NewImporter` 在**建立连接之前**打印，因此连不上服务端时也看得到参数；原先重复它的 `export started`/`import started` 已删除）。快照只打印**所选 `--format` 真正读取的字段**，判据与用法错误的拒绝逻辑、`--help` 里的范围标记同出自一张登记表 `internal/config/formatscope.go`：`-f sql` 不再打印 `char_del`/`col_del`/`row_del`/`escape`/`timestamp_fmt` 这些被忽略的 DEL 布局，`-f del` 不再打印 `statement_size`/`no_create`/`extended_insert`，`-f parquet` 两类都不打印（实测：`export` 的回显改动前对三种格式是**逐字节相同**的同一套 26 项，现在分别是 24/19/17；`import` 现在是 28/21/21；每一格都含 `format=`）。字段按「连接 → 输入输出 → 并行与流水线 → 字符集 → 该格式的专属布局 → 日志」排列，且补齐了 DEL 写入器一直在读、快照却从未打印的 `date_fmt`（两个裸值模式则直接体现为 `char_del`／`escape` 的空值）；`hex_blob` 打印的是**生效值**（`--blob-encoding auto` 时由引擎与字符集决定），与写入器用的是同一个判定函数；唯一例外是 `imex version` 子命令——它只往标准输出打印版本、Git commit、构建时间与 Go 版本四行，不产生任何日志记录（这些字段与横幅完全重复），因此可以安全地 `imex version | grep ...`。所有记录的消息统一为**小写、单行的 `<对象> <事件>`**：主要事件词是 `config`/`progress`/`completed`/`aborted`/`failed`（`started` 只出现在版本横幅 `imex starting` 里；如 `export config`、`shard export completed`、`insert batch failed`、`worker completed`），另有 `retrying`/`executing`/`applied`/`derived` 等状态词与交互 SQL 记录 `db interaction`（见「SQL 交互回显」），诊断告警则以 `slow` 开头（`slow insert batch`、`slow commit`）或以 `stalled` 结尾（`export scan stalled`），大小写敏感的一条 grep 就能覆盖全链路；配置、进度、完成、中止每次运行至多一条，慢批、扫描停顿与交互 SQL 按发生次数各一条。默认 `console` 布局与 `text` 布局都保证**一条记录 = 一个物理行**：值为空或含空白/控制字符/`"`/`\`/`=` 时按 slog 规则加引号转义（`row_del="\n"`、`char_del="\""`、`shard_key=""`），因此打印 DEL 定界符的配置行不会被真实换行拆开，切换 `--log-format` 也不改变字段切分；`--log-format` 只换布局、不改 `--log-level`。进度记录随 `--progress-interval` 定时打印，没有关闭开关；带 `--messages` 时进度同样写进文件。

`--messages` / `-m` 把命令行日志**追加**到该文件（与 DB2 的 `MESSAGES` 一致），文件是这次运行日志的唯一目的地：一条记录一个物理行，本次运行的第一条记录一定是版本横幅（文件在根命令打印横幅之前打开，所以它紧接在已有内容之后，而不是文件的绝对首行），`export/import config`（建连接之前）、定时进度、WARN 告警、`completed` 统计与收尾的 `command failed` 都在里面，stdout 与 stderr 一行也不打印；`--log-level`、`--log-format` 一样作用于文件，退出码不受影响（0 成功、1 运行时错误、2 用法错误），脚本照样能判断成败。已有内容不会被删除，多次运行按各自的横幅分段；工具不做截断、轮转或清理，需要每次独立文件请换路径或先自行删除。实测同一条注定失败的导出：**新文件**下带 `-m` 时 stdout/stderr 均 0 字节、文件 5 条记录、退出 1，而不带 `-m` 那次的 stderr 与该文件去掉时间戳/PID 前缀后 `diff` 逐行相同；先写入 `previous run` 再跑同一命令，旧行仍在，新记录从横幅开始追加。两类例外：未知选项在文件打开前就失败，错误只上 stderr 且不建文件；`-m` 路径无法创建时 `failed to create message file <path>: ...` 也只上 stderr。`--help` 与 `-m` 同时给不产生文件。`list`、`show` 与 `exec` 在这一点上更严格：`--messages` 只装日志与错误，**结果不被它接管**——没有 `--output` 时结果仍去 stdout（屏幕依然全静，因为日志进了文件），有 `--output` 时结果去该文件；`--output` 与 `--messages` 同路径是用法错误退出 2，此时文件已由日志打开过，因此文件里只有记录与那句拒绝。早期版本按 DB2 LOAD/EXPORT 风格另写一份 `SQL3104N/3105N/3107N/3109N/3110N` 报告，那份重复的记录与 `MessageWriter` 已整体删除，告警与失败只保留一条日志记录。会出现 WARN 的场景：导出侧 `--blob-encoding raw` 搭配非 utf8mb4 字符集、单行 INSERT 超过 `--statement-size`；导入侧读不到 `max_allowed_packet`（按保守值分批）、`--batch-size` 被 65535 占位符上限下调、无表头文件被当作表头丢弃首行、`insert_update` 命中无唯一键的表；另有三个诊断阈值告警：扫描 10 秒取不到行（`export scan stalled`）、单批 INSERT 超过 5 秒（`slow insert batch`）、单次 COMMIT 超过 5 秒（`slow commit`）。

### 错误堆栈开关

命令失败时统一以 **ERROR 级日志记录**输出（`level=ERROR msg="command failed" error="..."`），与其它诊断信息格式一致，不再单独打印裸 `Error:` 行。默认只含错误链文本；开启错误堆栈后会附带 pkg/errors 记录的完整调用栈（每一层 wrap 都带自身栈帧），便于排障。两种开启方式：

```bash
# 方式1：命令行标志（持久标志，所有子命令可用）
imex export --error-stack -h 127.0.0.1 -u root -p password -D mydb \
  -o /backup/users.del -q "SELECT * FROM nope"

# 方式2：环境变量（适合脚本/容器）
IMEX_ERROR_STACK=1 imex import -h 127.0.0.1 -u root -p password -D mydb \
  -i /backup/users.del -t users
```

输出示例（默认，无堆栈）：

```
time=... level=ERROR msg="command failed" error="failed to create exporter: Error 1146 (42S02): Table 'mydb.nope' doesn't exist"
```

开启 `--error-stack` 后，`error=` 字段内追加 pkg/errors 各层 wrap 的完整调用栈：

```
time=... level=ERROR msg="command failed" error="failed to execute query:
github.com/imex/internal/export.(*Exporter).exportSingle
	/path/exporter.go:185
...
export failed
github.com/imex/cmd.init.func2
	/path/export.go:111
..."
```

### 失败 SQL 回显与脱敏

导入/导出语句在服务端执行失败时（列不存在、类型不符、数值超长、约束冲突等），错误信息与日志（`--messages` 打开时在文件里）都会附带失败 SQL 的结构回显，便于定位。为防止敏感数据泄露，**默认不内联真实行数据值**，`?` 占位符只以类型/长度标签呈现：

```
Error: import failed: failed to insert batch (SQL: INSERT INTO `u` (`id`, `pw`) VALUES (?,?),(?,?) /* args: str(1), str(14), str(1), str(12) */): Error 1406 Data too long for column 'pw' at row 1
```

标签足以判断"哪一列、什么类型、多长、是否 NULL"，而不会把密码/个人信息写进长期留存的日志与日志文件。回显超过 2048 字节自动截断。确需内联真实值排障时显式开启（警告：真实数据将出现在 stderr，或出现在 `--messages` 文件）：

```bash
imex import --echo-sql-values ...
IMEX_ECHO_SQL_VALUES=1 imex import ...   # 环境变量方式
```

`--query` 的 SELECT 原文与 CREATE TABLE 语句不含行数据，失败时始终原文回显。

### SQL 交互回显

```bash
# 默认就能看到导出到底发了哪些语句
imex export -h 127.0.0.1 -u root -p password -D mydb \
  -o /backup/users.del --threads 4 -q "SELECT * FROM users" 2>&1 \
  | grep 'db interaction'
```

工具与数据库之间的**交互语句**逐条记成 `db interaction`，从 v0.16.0 起走 **info 级别，即默认就能看到**，不需要加 `--log-level debug`——跑在生产上的导入/导出出错时，第一个要确认的就是"工具究竟发了什么"。绑定参数按既有脱敏规则以 `num`/`str(长度)`/`bytes(长度)`/`NULL` 呈现，**真实值已可随 `--echo-sql-values` / `IMEX_ECHO_SQL_VALUES=1` 在交互日志中内联**（与失败 SQL 回显同一开关；开启后真实值进入 stderr 与 `--messages` 文件，且交互日志仍按 512 字节上限截断）。

覆盖范围是"语句数量不随行数增长"的那一类：导出侧的 `INFORMATION_SCHEMA` 分片统计与列类型、`MIN`/`MAX`、`LIMIT 0` 列探测、采样探针、`version_comment`、`SET TRANSACTION ISOLATION LEVEL REPEATABLE READ` 与 `START TRANSACTION WITH CONSISTENT SNAPSHOT`；导入侧的表/列/唯一键校验、表头判定、`SHOW VARIABLES max_allowed_packet`、`CREATE TABLE`、`DELETE`、`SET FOREIGN_KEY_CHECKS`；`list databases|tables|columns|indexes` 的那条元数据查询、以及 `show <kind>` 的那条 `SHOW CREATE …` 定义查询同样回显（自变更记录 127 起，导出不再读 `SHOW CREATE TABLE`，全工具只有 `show` 读它）。**逐行数据语句不打印**——攒批 INSERT/REPLACE 只在失败时经脱敏错误路径出现，因此默认日志不会因为导入百万行而膨胀。并行导出的每条记录都带 `worker=N` 与 `shard=N`：分片查询、以及每个分片连接自己开的快照都在其上；分片查询失败的文案也以 `(worker N, SQL: ...)` 开头。

体量实测（本地 MariaDB 10.6.23，20 万行表；下列字节数都是**整份命令日志**的大小，不是交互记录单独的字节）：串行导出 3 条记录、1,029 字节；`--threads 4` 自动 8 分片 32 条、5,928 字节（同一命令复跑在 5,884–5,929 字节间浮动，长度由分片边界的浮点写法决定）（每个分片连接各 2 条快照语句 + 1 条分片 SELECT）；导入 20 万行 SQL 文件 4 条、DEL 文件 5 条；`list tables` 1 条。开销与副作用实测：同一条 8 分片导出提到 `--log-level warn` 只剩版本横幅 1 条、151 字节，两级的产物 md5 逐字节相同（`2ac5b51d2374…`），三轮交替计时 99/104/103 ms 对 104/100/102 ms，看不出差别；导入 20 万行同样为 warn 1,079–1,242 ms 对 info 1,095–1,119 ms，默认级别日志里已知行值 `value-199999` 命中 **0**，落库 200,000 行与源表的 `BIT_XOR(CRC32(...))` 同为 `2180467309`。与逐条对比服务端 `general_log` 的结果：凡经 imex 代码发出的语句全部可见（改前 7 条里只见得到 2 条），唯一看不到的是**驱动自己注入**的 `SET NAMES`（由 `--default-charset` 决定，不经过本工具的日志），`--session-var` 的取值则在开局以 `session variables will be set on every connection vars=[...]` 记录。要一条不漏就查服务端 `general_log`。

两条与日志对账有关的写法差别：回显的是**语句本身**，服务端收到的是同一条语句再加 `/* imex:<commit7> */` 前缀（见下一节）；日志级别提到 `warn` 或 `error` 时交互记录一条都不打，这是把它关掉的唯一开关，不另设选项。`--messages` 文件里出现的内容与命令行一致，因此回显同样进那个文件；脱敏规则保证其中不含行数据值。

单条交互记录的语句文本上限是 **512 字节**（`MaxSQLInteractionPreview`），比失败回显的 2048 字节小：一次运行只打一条的错误需要看全，而交互记录每发一条语句就打一条，并行导出还会把用户整条 `--query` 塞进每个分片的 SELECT。超限处在空白边界截断并补 ` /* ... truncated */`，脱敏规则不变——两个上限共用同一个渲染器，不会走偏。**即便如此，长 SQL × 高分片仍会把日志推到几十~上百 KB**：实测一条 3,522 字节的 `SELECT ... WHERE id IN (1..899)` 配 `--threads 32`（64 个分片区间）产出 36,550 字节，上限前整份日志 **165,731 字节**（200 条交互记录占 153,585 字节、最长一条 2,138 字节），加上限后同一命令复跑在 **67,497–67,777 字节**之间（同样 200 条记录占 55,348–55,539 字节、最长一条 603–604 字节，浮动来自分片边界的浮点写法），其余是既有的固定行，最长的一条是 3,991 字节的 `export config` 快照。普通规模不受影响：同一轮 300 万行 `--threads 64` 导出仍是 268 行 / 35,788 字节且产物 md5 与加上限前逐字节相同，导入 20 万行 DEL 文件仍是 9 行 / 2,051 字节。日志体积敏感的作业请把级别提到 `--log-level warn` 关掉回显，或降 `--threads` 减少分片数（分片区间最多 64，随 `--threads` 增长）。

### 运行时 SQL 归因注释

默认情况下，工具在自己**主动执行**的语句前追加一段自描述注释 `/* imex:<commit7> */`（commit 为构建经 ldflags 注入的 git 短哈希前 7 位）。目的是在数据库 `general_log`、慢查询日志或审计流里，按该前缀即可过滤出"imex 执行的语句"，并据 commit 定位到具体二进制版本。

加注释的范围是**工具对数据/结构/元数据主动发起的语句**：

- 导出：主 `SELECT`、并行分片查询、列探测（`LIMIT 0`）、主键/唯一键/列类型/min-max 探测
- 结构定义：`show table|view|trigger|event|procedure|function` 的 `SHOW CREATE …`（导出不在此列——SQL 产物只有数据）
- 导入：`INSERT` / `REPLACE` / `INSERT … ON DUPLICATE KEY UPDATE` / `DELETE` / `CREATE TABLE`、目标表与列的存在性/类型校验查询

**不加**注释的是工具的连接期与事务期内部控制语句：`SET NAMES` 与 `--session-var`（不进普通语句执行路径：MySQL 由 DSN 在建连时发出、pg 由 AfterConnect 钩子、dm 由装饰过的 Connector）、`SET FOREIGN_KEY_CHECKS`，以及 `START TRANSACTION` / `SET TRANSACTION` / `COMMIT` / `ROLLBACK`。

可用 `--no-sql-tag` 或 `IMEX_NO_SQL_TAG=1` 关闭该注释。dev 构建（`GitCommit=unknown`）或注入值非合法十六进制哈希时不加注释，保持日志零噪音；注释内容限定为 `[0-9a-f]`，不会提前闭合或注入。该注释**只作用于运行时发往服务端的语句，导出文件内容不受影响**（导出的 SQL 文件不写此注释）。若 `--query` 含优化器 hint `/*+ … */`，前导普通块注释不影响 hint 解析（hint 仍紧跟 `SELECT`）。

### 密码加密

为避免在 `ps` 命令中泄露明文密码，可以使用 PBKDF2-HMAC-SHA256 + AES-256-GCM 加密密码：

```bash
# 1. 设置加密密钥（环境变量）
export IMEX_KEY="your-secret-key"

# 2. 加密密码
imex encrypt "my-password"
# 输出: ENC:GWmxdaDgE9vyGSiE5SVPKTidlv5WX+Fmhhr79qvsPu39e9fGUuiUT9nfCDXtre0RToSljtNCdA==

# 3. 使用加密后的密码执行导出/导入
imex export -h 127.0.0.1 -u root -p "ENC:GWmxdaDgE9vyGSiE5SVPKTidlv5WX+Fmhhr79qvsPu39e9fGUuiUT9nfCDXtre0RToSljtNCdA==" \
  -D mydb -o backup.sql -q "SELECT * FROM users"
```

**自动化脚本示例：**

```bash
#!/bin/bash
# 设置密钥（从安全存储获取）
export IMEX_KEY="my-secret-key"

# 加密密码（只需执行一次，保存结果）
ENCRYPTED_PWD=$(imex encrypt "actual-password")

# 批量导出多个数据库
for db in db1 db2 db3; do
    imex export -h 127.0.0.1 -u root -p "$ENCRYPTED_PWD" -D "$db" -o "${db}.sql" -q "SELECT * FROM users"
done
```

**安全特性：**
- ✅ `ps` 命令看不到明文密码（只显示 `ENC:` 开头的密文）
- ✅ AES-256-GCM 加密，密钥经 PBKDF2-HMAC-SHA256（600000 次迭代）从 `IMEX_KEY` 与每条密文独立的 16 字节随机盐派生（相同密码两次加密结果必不同；离线尝试密钥的代价实测从约 94 万次/秒降到约 3 次/秒）
- ✅ 密钥通过环境变量传递（不暴露在命令行）
- ✅ 自动解密（export/import 命令自动识别 `ENC:` 前缀并解密）

**注意事项：**
- 加密密钥必须通过 `IMEX_KEY` 环境变量设置
- 密钥丢失将无法解密密码，请妥善保管
- 建议在自动化脚本中使用密钥管理服务（如 Vault）存储密钥，由运行环境注入 `IMEX_KEY`
- 工具只从 `IMEX_KEY` 环境变量读密钥，**不提供 `--key-file` 之类的密钥文件选项**：密钥托管属部署侧职责
- `IMEX_KEY` 是这套机制里唯一的秘密：PBKDF2 只抬高猜测成本，不会把人可记忆的口令变成强密钥
- 2026-10-26 之前的 `ENC:` 密文全部失效（布局改为 `salt ‖ nonce ‖ 密文+标签`，无版本位、不做兼容），需用当前版本重新执行一次 `imex encrypt`

## 文件格式示例

### DEL 格式

```
"id","name","email","created_at"
1,"Alice","alice@example.com","2026-01-01 10:00:00"
2,"Bob","bob@example.com","2026-01-02 11:00:00"
3,"Charlie","charlie@example.com","2026-01-03 12:00:00"
```

**字段按真实类型分别落盘**：数值列（`INT`／`BIGINT`／`DECIMAL`／`FLOAT`／`DOUBLE` 等，来自驱动列类型 `KindNumber`）裸写、不加字符定界符——如上面的 `1`；其余一切（字符串、枚举、`JSON`、日期时间各型、列名表头）仍用 `--char-del`（默认 `"`）包裹。判定只认列类型：查询里未经计算的表达式列、或类型未知（如 `SELECT 1+1`）时按保守的字符串处理、仍带引号。「数值 wire text 只含 `[-+.eE0-9]`」这个前提自 `v0.50.0` 起由导出侧**逐列校验**兜住：数字列裸写时，`--col-del`／`--row-del` 只要取到可能出现在数值文本里的字符——数字、`+`、`-`、`.`、`e`／`E`，以及 `NaN`／`Inf` 用到的字母——导出就在写第一行之前以可读错误退出（文案给出两条出路：换一个不可能出现在数值文本里的分隔符，或在查询里把该列转成字符型），**不落半份文件**；`±Inf`／`NaN` 与有限值同一判据（默认的列分隔符逗号落在判据之外，故默认布局零影响）。校验只在同一条路径上跑：不带这类分隔符时产物布局一字未改（DEL 既有单测逐记录钉住字节、九条跨引擎矩阵腿 1,296 格逐格相等），无包裹符模式与 `--header off` 同受保护（真库取证见变更记录 209 的 P3／P4）。NULL 依旧是裸空字段（与空串 `""` 可分）。导入侧逐字段按自身引号状态解析，天然接受这种混合布局，三方格式往返实测无损。

### Parquet 格式

Parquet 文件为二进制列式存储，无法直接文本预览。所有列统一存储为可空 UTF-8 字符串，NULL 保留为 Parquet NULL，行序与 `--query` 结果一致。

> 二进制列（BLOB/BINARY 等）在 Parquet 中存为不带 UTF-8 标注的原始 BYTE_ARRAY，非 UTF-8 内容可完整往返（实测 HEX 指纹一致）。

```bash
# 查看 schema（需要 parquet-tools 或 DuckDB 等工具）
parquet-tools schema /backup/users.parquet
# message schema {
#   optional binary id (STRING);
#   optional binary name (STRING);
#   optional binary email (STRING);
# }
```

### SQL 格式

```sql
INSERT INTO `users` (`id`, `name`, `email`, `created_at`) VALUES (1,'Alice','alice@example.com','2026-01-01 10:00:00');
INSERT INTO `users` (`id`, `name`, `email`, `created_at`) VALUES (2,'Bob','bob@example.com','2026-01-02 11:00:00');
```

产物**只有数据**：逐行 `INSERT`，**不含任何前导**（历史上曾写一行 `/*!40101 SET NAMES utf8mb4 */;`，为让同一份 SQL 文件跨 MySQL/PostgreSQL/达梦 通用回放而移除；`imex import` 仍会跳过旧文件里的这类前导语句），没有任何 DDL 与分节注释。建表语句由 `imex show tab users -D mydb -o users_ddl.sql` 单独取，要一个自带结构的文件就把两个产物拼起来（`cat users_ddl.sql users.sql > full.sql`）：这份拼接文件交给标准 `mysql`/`psql` 客户端可一次建表并灌数据，而 `imex import` 不重放 DDL，它跳过 `CREATE` 只导 `INSERT`，所以先用建表语句把表建好、再以 `--mode insert` 导入即可。

SQL 文件的默认布局是**每行一条 INSERT**（mysqldump `--skip-extended-insert` 的布局），`--extended-insert` 才把多行合并进一条语句。攒批交给导入侧是刻意的分工：导入器把语句拆成行后按 `--batch-size` 重新组批，文件是单行还是合并布局，服务端收到的语句一模一样（实测 20,000 行、`--batch-size 1000`：单行文件 20,000 条语句与合并文件 1 条语句都只产生 20 条服务端 INSERT）。合并布局在导出侧换到的只有体积——100 万行窄表实测：单行 2.5 s / 峰值内存 33 MB / 278,790,434 B（gzip 28,247,005 B），合并 2.7 s / 70 MB / 153,792,809 B（gzip 27,050,101 B，19 条语句）；代价是导入侧要一次性解析整条语句，同一份数据在 `--batch-size 1000` 下峰值内存 44 MB（单行）对 216 MB（合并）。

数值列按列类型写成裸字面量（不加引号），与 mysqldump 的 `VALUES (1,'Alice',…)` 一致：`INT`/`BIGINT`（含 `UNSIGNED`）、`DECIMAL`、`FLOAT`、`DOUBLE` 都直接输出驱动返回的文本；字符串、日期时间与 `YEAR` 仍加引号（`YEAR` 是独立列类型，`'0000'` 的写法保持可读且不依赖两位年份规则）。元组内部与元组之间的分隔符都是 `,`，元组之间的连接形态是 `),(`（无空格）；列名列表仍保留 `, ` 便于阅读。实测 3 行边界表：`BIGINT UNSIGNED` 最大值、`DECIMAL(65,30)` 的 65 位精度、`DOUBLE` 的 `5e-324` 都原样回导，旧（带引号）与新（裸字面量）两种文件加载后的 `CHECKSUM TABLE` 相同。

### 三类格式共有的值处理

- **`YEAR` 零值**：MySQL/MariaDB 文本协议把 `YEAR(0000)` 发回裸字符串 `0`，直接回导会被服务端两位 YEAR 规则解释成 2000。导出时识别 YEAR 列并统一写成 `0000`，DEL/SQL/Parquet 一致（实测 `--format del` 得 `"1","0000",`，`--format sql` 得 `'0000'`）。
- **NULL 与空字符串**：DEL 默认模式下 NULL 是不加定界符的空字段、空串是 `""`，可区分；`--char-del ''` 下两者形态相同，回读一律按 NULL。SQL 用 `NULL` 与 `''` 区分。Parquet 用列式 NULL 区分。
- **二进制列**：DEL/SQL 在 hex 生效（`--blob-encoding hex`，或 `auto` 判定为 hex）时写 `0x…`，空值写 `0x`；Parquet 存原始 BYTE_ARRAY，不做 UTF-8 标注。
- **日期与时间戳**：`--date-fmt`/`--timestamp-fmt` 仅作用于 DATE 与 DATETIME/TIMESTAMP 列，其余列不受影响。

## 历史版本记录

> **全部 22 节逐版记录（v0.6.0 → v0.38.0）已外迁至 [`docs/CHANGELOG.md`](docs/CHANGELOG.md)**：原文一字未改，仅换载体；按「历史只追加」纪律保留，描述的是各版本**当时**的改动，**不代表当前行为**。旧版本里与当前实现不一致的口径属正常历史存档，不是待修错误；当前口径一律以本文上半部分为准，每轮完整理由见 `docs/requirements.md` 十四节编号变更记录。

最近三版摘要（完整记录见 [`docs/CHANGELOG.md`](docs/CHANGELOG.md)）：

| 版本 | 档位 | 一句话摘要 | 变更记录 |
|---|---|---|---|
| v0.38.0 | Y | 达梦 `export --threads 2–256` 由连库前退 2 翻为真并行（分片规划器加达梦目录方言、复合键按列序展开、分片语句按引擎语法重渲染），顺带修掉反引号回渲染与字面量反斜杠转义两处缺陷；`--help` 一字未改 | 170 / 171 |
| v0.37.0 | Y | `imex list` 子命令短名升为主名、全名降为等价别名，与 `show` 对齐；父命令缺对象提示同步改列短名 | 169 |
| v0.36.1 | Z | `list`／`show` 父命令遇连接选项简写时，`unknown shorthand flag` 报错追加一句「缺 object 子命令」并列举具体对象清单 | 168 |

> 更早 19 节（v0.6.0 → v0.35.0 的修复记录、v0.14.0 → v0.17.0 的功能记录）全部在 `docs/CHANGELOG.md`，查看某一版请在该文件内按版本号检索。

## 项目结构

```
imex/
├── main.go                    # 程序入口
├── main_test.go               # 日志消息风格静态守卫（go/ast）
├── cmd/
│   ├── root.go                # 根命令和版本命令
│   ├── export.go              # export 子命令（RunE 与参数校验）
│   ├── export_flags.go        # export 子命令 flag 注册
│   ├── import.go              # import 子命令（RunE 与参数校验）
│   ├── import_flags.go        # import 子命令 flag 注册
│   ├── list.go                # list 子命令树（8 个对象、输出选项与校验）
│   ├── show.go                # show 子命令树（6 个 kind、对象名解析与校验）
│   ├── output_channel.go      # list/show 共用的结果通道（缓冲投递、--no-overwrite 拒绝、同路径守卫）
│   ├── validate.go            # 共享参数边界校验（port/threads/statement-size/log-level/分隔符解析/格式适用性）
│   ├── option_scope.go        # 把格式适用范围写进 flag 自己的帮助文本（与拒绝逻辑同一张表）
│   ├── cli_matrix_test.go     # 参数组合矩阵与退出码契约测试
│   ├── list_test.go           # list 校验、命令树与帮助宽度测试
│   ├── show_test.go           # show 命令树、kind 唯一性、通道 flag 与校验测试
│   ├── output_channel_test.go # 通道矩阵、--no-overwrite、同路径守卫测试
│   ├── validate_fuzz_test.go  # 校验函数 fuzz 测试
│   └── encrypt.go             # encrypt 子命令（密码加密）
├── internal/
│   ├── backend/
│   │   ├── backend.go         # 方言接口（35 个方法）、`--engine` 取值解析与折叠（`Parse`/`Normalize`）与 `backends` 注册表
│   │   ├── dsn_mysql.go       # MySQL 连接串构造与 29 个驱动保留参数
│   │   ├── dberr_mysql.go     # MySQL 瞬态错误码表（7 个码）与取码方式
│   │   ├── dberr_postgres.go  # PostgreSQL 瞬态 SQLSTATE 表（9 个码）与 `*pgconn.PgError` 取码（134 轮）
│   │   ├── dberr_dameng.go    # 达梦瞬态码表（4 个驱动连接层码）与 `*dm.DmError` 取码（135 轮）
│   │   ├── charset_mysql.go   # MySQL 的 16 个 `--default-charset` 名字与 `KnownCharset`（134 轮自 `cmd` 下沉）
│   │   ├── show_mysql.go      # MySQL 的六条 `SHOW CREATE …` 与定义结果列名（133 轮自 `internal/show` 下沉）
│   │   ├── refusals.go        # 选项拒绝表的数据形状（`Command`/`RunOptions`/`Refusal`，不含引擎名）
│   │   ├── refusals_mysql.go  # MySQL 的拒绝表为空、字符集校验恒通过
│   │   ├── refusals_postgres.go # pg 的选项拒绝表（export 4 / import 3 / list 1 / show 1）与 `client_encoding` 校验
│   │   ├── refusals_dameng.go # dm 的选项拒绝表（135 轮建表；180 轮起 export 1 / import 1 / list 1 / show 1）
│   │   ├── dsn_dameng.go      # 达梦连接串构造（恒带 `compatibleMode=oracle`）与驱动保留参数表（135 轮）
│   │   ├── types_dameng.go    # 达梦 Oracle 模式类型词表：一行同时回答分类、二进制、取值文本与绑定形态四类（135 轮，142 轮加 `bind`）
│   │   ├── bind_dameng.go     # 达梦导入侧的取值绑定规则：六个 bind 类别、五个实测上限常量与三条缺陷的修法（142 轮）
│   │   ├── types.go           # 类型词 → `common.ColumnKind` 的共享词表与二进制列判定（不含引擎名）
│   │   ├── mysql.go           # MySQL/MariaDB/OceanBase 方言
│   │   ├── postgres.go        # PostgreSQL 方言（`$n`、`client_encoding` 表、类型与二进制词表、单元格文本规则）
│   │   ├── dameng.go          # 达梦 DM8 Oracle 兼容模式方言（`?`、双引号引用、强制 0x hex、保守 4 MiB 批次预算、`BindFixups` 逐列问类型表）（135 轮，142 轮加）
│   │   ├── dameng_sessionvar.go # dm 的 --session-var：装饰 driver.Connector，在每条新物理连接重放 ALTER SESSION SET（180 轮）
│   │   ├── backend_test.go    # 三方言逐字节对照与注册表测试（含 `BindFixups` 的逐引擎逐位置断言，142 轮）
│   │   ├── types_test.go      # 类型词表分类断言
│   │   ├── dberr_test.go      # 码表归属与三方言瞬态判据断言
│   │   ├── dberr_postgres_test.go # pg 的 9 个瞬态 SQLSTATE、缺席码与 `*pgconn.PgError` 拆包
│   │   ├── dameng_test.go     # 达梦的时间文本、瞬态码表与 16 位截断防护、upsert 未实现，以及单一类型表「分类即改写」的五条防漂移断言（135 轮、137 轮）
│   │   ├── bind_dameng_test.go # 五个绑定适配器与四条 helper 的取值对照，含驱动十进制的 `#` 文本 oracle（142 轮）
│   │   ├── charset_mysql_test.go # MySQL 16 个字符集名字与 `KnownCharset` 的裁空白/折叠
│   │   ├── dsn_mysql_test.go  # 连接串 golden 与保留参数清单
│   │   ├── refusals_test.go   # 拒绝表的顺序、触发条件与文案取值
│   │   └── show_mysql_test.go # 六条定义语句与结果列名的逐字断言、pg 侧空回答（133 轮）
│   ├── config/
│   │   ├── config.go            # 配置定义与默认值（连接/超时/字符集/DelModifier/导出导入选项）
│   │   ├── list.go              # list 配置与输出格式枚举
│   │   ├── show.go              # show 配置（对象名、库限定、结果通道选项）
│   │   └── formatscope.go       # 格式适用范围登记表（校验拒绝文案、帮助文本标记、配置回显字段三处共用）
│   ├── common/
│   │   ├── util.go              # 工具函数（定界符解析、文件大小）；DSN 构建在 internal/backend/dsn_mysql.go
│   │   ├── colkind.go           # `ColumnKind` 输出词汇（writer/reader 共用，词表在 internal/backend/types.go）
│   │   ├── sessionvars.go       # 会话变量解析与 SQL 字面量处理（--session-var；保留名由引擎以谓词交出）
│   │   ├── sqlpreview.go        # 失败 SQL 与 db interaction 的 SQL 回显/脱敏（--echo-sql-values）
│   │   ├── sqltag.go            # 运行时 SQL 归因注释 /* imex:<commit> */（--no-sql-tag）
│   │   ├── dberr.go             # 瞬态错误判定的中性链（网络错误/文本兜底）+ 判据注入口；MySQL 码表在 internal/backend/dberr_mysql.go
│   │   ├── retry.go             # 重试策略（次数、指数退避、抖动、ctx 取消）
│   │   ├── pool.go              # 连接池老化（ConnMaxIdleTime / ConnMaxLifetime）
│   │   ├── usage.go             # 用法错误分类（退出码 2）
│   │   ├── log.go               # 日志模块（console/text 两种格式、版本信息、启动日志）
│   │   ├── diag.go              # 诊断辅助（阈值告警 WarnIfSlow、扫描停顿 StallWatch）
│   │   ├── stats.go             # 吞吐统计、速率计算与定时进度计时器（停止时排空在写的记录）
│   │   ├── password.go          # 密码加密/解密（PBKDF2-HMAC-SHA256 派生 + AES-256-GCM）
│   │   └── detect.go            # 服务端 max_connections 读取（并行 worker 上限告警）
│   ├── export/
│   │   ├── exporter.go          # 导出调度器（单线程流水线、并行分片与合并、blob-encoding 判定）
│   │   ├── configlog.go         # 配置回显（按 --format 过滤字段、blob-encoding 取生效值）
│   │   ├── del_writer.go        # DEL 格式写入器（双写/反斜杠转义、字段缓存优化）
│   │   ├── sql_writer.go        # SQL 格式写入器（默认每行一条 INSERT、`--extended-insert` 才按字节攒批、快速路径优化）
│   │   ├── parquet_writer.go    # Parquet 格式写入器（列式存储）
│   │   ├── shard.go             # 分片逻辑（主键/唯一键检测）
│   │   ├── diag.go              # 导出侧诊断常量（扫描停顿 10 秒、分片速率换算）
│   │   └── sql_parser.go        # SQL 解析器（JOIN 检测）
│   ├── import/
│   │   ├── importer.go          # 导入调度器（单线程流水线、并行 worker、列映射、攒批）
│   │   ├── configlog.go         # 配置回显（按 --format 过滤 DEL 字段）
│   │   ├── batchcap.go          # 攒批上限（max_allowed_packet 字节预算 + --statement-size 压低 + 65535 占位符）
│   │   ├── diag.go              # 导入侧诊断常量（慢批/慢提交 5 秒、批字节估算、worker 速率）
│   │   ├── session.go           # 写入会话（事务、重连回放、空闲提交、commit-count）
│   │   ├── record_reader.go     # 无上限记录读取器（自定义 SplitFunc，零拷贝别名）
│   │   ├── del_reader.go        # DEL 格式读取器（文本修饰符反解、0x 解码、达梦偏移量加空格、值适配器在修饰符之后）
│   │   ├── sql_reader.go        # SQL 格式读取器
│   │   └── parquet_reader.go    # Parquet 格式读取器（按文件 schema 判定内容字节、只在目标引擎要时交出去、达梦偏移量加空格）
│   ├── list/
│       ├── list.go              # 执行查询、逐行读取并交给渲染器
│       ├── queries.go           # 对象名与别名顺序、`BuildQuery()` 的引擎分派表（引擎经 `backend.Normalize` 折叠后再选）
│       ├── queries_mysql.go     # information_schema 查询构建（对象、范围、pattern、type）
│       ├── queries_pg.go        # `--engine pg` 的同构语句（pg_catalog / information_schema，`$n` 顺序编号）
│       ├── queries_dameng.go    # `--engine dm` 的同构语句（`SYS.DBA_*` 目录，`?` 顺序占位）（135 轮）
│       ├── aliases.go           # 对象简写注册表（dbs、tab、trg…）
│       ├── render.go            # table 对齐输出
│       ├── queries_test.go      # 查询构建测试
│       ├── queries_dameng_test.go # 达梦目录查询的分派、列名对齐、`?` 与绑定参数一一对齐、范围与转义（135 轮）
│       ├── aliases_test.go      # 简写唯一性与注册表隔离测试
│       └── render_test.go       # 渲染与 NULL/转义测试
│   └── show/
│       ├── show.go              # kind 注册表、对象名解析、SHOW CREATE 执行与定义列选取
│       └── show_test.go         # 名字切分/引号转义、定义列按名选取与回退测试
├── test/
│   └── integration/             # 集成测试
│       ├── roundtrip_test.go    # 离线往返（导出写入器→导入读取器：转义/换行/0x/NULL 与空串/单行 INSERT/DEL 修饰符）
│       ├── live_mysql_test.go   # 真实 MySQL 端到端（默认跳过，需 IMEX_TEST_DSN）
│       ├── dm_live_test.go      # 达梦→MySQL 跨语法定义重建端到端（需 IMEX_TEST_DM_DSN 与 IMEX_TEST_DSN 两个门）
│       ├── option_matrix_test.go # 真实 CLI 交叉选项矩阵（argv 驱动编译出的二进制，同上门控）
│       ├── list_test.go         # list 八类对象、table 格式、stdout/stderr 分离与用法错误
│       ├── show_test.go         # show 六个 kind 的定义文本、库限定名、别名与回放
│       ├── channel_test.go      # list/show 输出通道、同路径拒绝、--no-overwrite
│       ├── lock_contention_test.go # 重复主键 × 导入并发的锁冲突回归（真实二进制 + 真实库）
│       └── export_cli_test.go   # 导出 CLI 三项：schema 限定查询、产物无 DDL 且旧选项为未知选项、`-q @file`
├── docs/
│   ├── requirements.md          # 需求文档
│   ├── cli-oracle.txt           # 已发布二进制的 --help 契约快照（回归基线）
│   └── CHANGELOG.md             # 逐版修复／功能记录（22 节历史存档，2026-11-14 由 README 外迁）
├── go.mod
├── go.sum
├── Makefile
├── Dockerfile
└── README.md
```

## 技术栈

- **开发语言**：Go 1.26+
- **MySQL 驱动**：github.com/go-sql-driver/mysql v1.9.3
- **命令行框架**：github.com/spf13/cobra v1.10.2
- **SQL 解析**：vitess.io/vitess（JOIN 智能检测）
- **Parquet 支持**：github.com/parquet-go/parquet-go v0.26.4
- **错误与堆栈**：github.com/pkg/errors（错误链 + 可选调用堆栈，`--error-stack` 开启）
- **日志**：标准库 log/slog

## 许可证

MIT License
| SQL 导出逐行在 `strings.Builder` 里拼值、再整行复制进批次、刷新时再复制进 `bufio`，300 万行单线程合并要 2.95 s，一次导出触发 215 次 GC | SQL 写入器改为字节追加：`row`/`batch` 改用复用的 `[]byte`，数值与字符串直接追加（`appendQuotedSQL` 就地转义），合并批次一次写出。同一张 300 万行表、5 次交错实测中位数：单行 2.73→2.33 s（-15%）、合并单线程 2.95→2.21 s（-25%）、合并 4 线程 2.16→1.70 s（-21%），SQL 产物 md5 全部不变；GC 次数 362→213、215→71；峰值 RSS 单线程 56→50 MB、4 线程 156→139 MB。DEL 写入器试改后仅 1–3%，已回退，`del_writer.go` 未改。 |
