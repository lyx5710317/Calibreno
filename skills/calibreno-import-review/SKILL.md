---
name: calibreno-import-review
description: 用 Calibreno 的 MCP 复核导入批次和全库重复文件。适用于查待整理、导入失败、待补元数据以及核对同格式的完全相同文件。
---

# Calibreno 导入与重复文件复核

看当前连接的工具列表。用 `get_library_context {}` 核对书库名称和 `library_id`，向批次和查重工具传入该 ID。应用切换书库时，重新定位批次和书籍。旧版缺少相应工具或批次工具需要运行中的桌面应用时，说明可用范围。

## 复核导入批次

1. 用 `list_import_batches` 找批次，待整理任务可用 `pending_only:true`。按批次的来源名称、创建时间和 `batch_id` 辨认用户指定的批次。
2. 用 `get_import_batch {"library_id":"已核对的ID","batch_id":"返回的批次ID"}` 查看明细。可用 `pending_only:true` 只看未决项。需要完整统计时使用完整范围，按 `next_offset` 取得所需页。记录各项的 `state`、`problem` 和 `metadata_needed`，分别报告待处理、待复核、待补资料和失败。带 `book` 或匹配候选的条目可用 `get_book` 核对所指向的书目。候选返回上限为 25，`candidate_count` 可说明是否只看到了部分候选。
3. 报告批次 ID、完成与待处理数量、典型问题和可供复核的书目。批次工具读取保存的快照，继续导入和处理未决项请使用桌面「待整理」。

## 核对相同文件

- 调用 `scan_duplicate_formats` 时可用 `format` 限定 EPUB 等格式。按 `next_offset` 查看下一页分组。需要一个大组的更多书目时，在该组的位置用 `limit:1` 和 `book_offset`，沿 `next_book_offset` 继续。每页都会重新扫描，书库变化后重新核对目标分组。
- 同一组表示某一种格式的文件逐字节相同。要判断两条书目能否合并，另用 `get_book` 核对所有现有格式、ISBN、版次、出版社和出版日期。保留不同版本和可能互补的格式。书名或 ISBN 单独相同的条目仅作为候选。
- 输出重复的格式、分组和相关书籍 ID，说明已扫描范围和 `files_unreadable`。只有扫描过的文件纳入结论。此流程以只读报告结束。
