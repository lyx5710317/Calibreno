---
name: calibreno-convert-and-transfer
description: 用 Calibreno 的 MCP 转换书库文件、跟进 PDF 选页试转，或向用户指定的 KOReader、BOOXDrop、微信读书发送书籍并核对回执。
---

# Calibreno 转换与传书

先看当前连接的 MCP 工具和参数。用 `get_library_context {}` 确认书库与 `library_id`，并检查 `allows_changes`。用 `search_books` 找书，按需要用 `get_book {"id":42}` 核对书目、版本及现有格式。权限或工具缺失时报告限制，保留可用的查书结果。

## 转换及 PDF 选页试转

1. 查看 `conversion.available` 和 `conversion.routes`，按实际支持的源、目标格式调用 `convert_book {"library_id":"已核对的ID","book_id":42,"from":"MOBI","to":"EPUB"}`。已有目标格式时先核对现有文件是否适用。全书转换在同一书目增加格式，保留源文件和已存在的格式。
2. 只试转 PDF 的指定页时，选 `from:"PDF"`、`to:"EPUB"`，在 `pages` 传升序且不重复的物理页码，最多 20 页，从 1 开始计数。按原文需要指定 `source_layout`、`pdf_language` 或强制 `ocr:true`。试转保存所选页的识别记录。仅获准试转时，报告保存页和 `result.reviewPages` 后结束这一轮。
3. 记下 `job_id`，通过 `get_conversion_job {"job_id":"返回的任务ID"}` 查询进度，直到完成、失败或取消。用户要求取消时调用 `cancel_conversion_job` 并查询最终状态。全书转换成功后用 `get_book` 核对新增格式。继续 PDF 全书转换时沿用已核对的识别设置并省略 `pages`。

## 向指定目标传书

1. 仅发送用户已明确授权的书籍和目标。用 `list_transfer_targets {}` 核对目标名称、`id`、`state` 和 `formats`，选择用户指定且为 `ready` 的目标。连接或登录发生变化时重新查询。BOOXDrop 显示可用表示地址已配置，收书情况以回执为准。所需格式缺失时，先报告或完成用户授权的转换，再复查书籍格式和目标。
2. 用 `send_books` 提交 `library_id`、`target_id` 和 `book_ids`，一次最多 100 个不同的书籍 ID。用户指定格式时填 `format`，否则按目标偏好选用已有文件。首次提交可附本次发送专用的 `request_id`。同一个 MCP 服务实例中需要恢复同一次提交时，复用原键、原参数和书籍 ID 顺序。已拿到 `job_id` 时直接查询。服务重启或任务记录找不到时，先核对设备端结果。
3. 用 `get_transfer_status {"job_id":"返回的任务ID"}` 跟进并逐本报告 `books` 的结果。只有 `confirmed` 计入本次确认收书。`duplicate` 表示本次已跳过，用 `previous_state` 区分此前已确认与待核对。`pending`、`unconfirmed` 和此前仍待核对的条目留待用户核验，避免自动重发。登录过期请用户到 Calibreno 完成登录。失败或跳过的书保留原因，另行确认补发范围。
