---
description: Write the undergraduate thesis from completed Spec Kit implementation and measurement evidence. This is the final SDD stage and must run only after implementation, validation, and board measurements are complete.
---

## User Input

```text
$ARGUMENTS
```

You **MUST** consider the user input before proceeding (if not empty). User input may specify thesis title, university, language, citation style, required chapters, template path, or output format. If it is empty, use the project defaults: Chinese undergraduate engineering thesis, Markdown output under `thesis/`, and the chapter structure below.

## Pre-Execution Checks

**Check for extension hooks (before thesis writing)**:
- Check if `.specify/extensions.yml` exists in the project root.
- If it exists, read it and look for entries under the `hooks.before_thesis` key.
- If the YAML cannot be parsed or is invalid, do not skip silently: tell the user that `.specify/extensions.yml` could not be read (include the parser error) and that no hooks were checked, including any mandatory (`optional: false`) hooks registered there, then continue normally.
- Filter out hooks where `enabled` is explicitly `false`. Treat hooks without an `enabled` field as enabled by default.
- For each remaining hook, do **not** attempt to interpret or evaluate hook `condition` expressions:
  - If the hook has no `condition` field, or it is null/empty, treat the hook as executable.
  - If the hook defines a non-empty `condition`, skip the hook and leave condition evaluation to the HookExecutor implementation.
- For each executable hook, output the following based on its `optional` flag:
  - **Optional hook** (`optional: true`):
    ```
    ## Extension Hooks

    **Optional Pre-Hook**: {extension}
    Command: `/{command}`
    Description: {description}

    Prompt: {prompt}
    To execute: `/{command}`
    ```
  - **Mandatory hook** (`optional: false`):
    ```
    ## Extension Hooks

    **Automatic Pre-Hook**: {extension}
    Executing: `/{command}`
    EXECUTE_COMMAND: {command}

    Wait for the result of the hook command before proceeding.
    ```
    After emitting the block above you MUST actually invoke the hook and wait for it to finish before continuing.
- If no hooks are registered or `.specify/extensions.yml` does not exist, skip silently.

## Goal

Write the final thesis draft for the current feature **only from repository evidence**. This command is the last stage of the Spec Kit SDD flow and MUST NOT run until implementation, validation, and required board measurements have been completed. It must never invent measured numbers, test results, figures, citations, or completion claims.

## Hard Preconditions

Run `.specify/scripts/powershell/check-prerequisites.ps1 -Json -RequireSpec -RequirePlan -RequireTasks -IncludeTasks` from the repository root and parse `FEATURE_DIR` and `AVAILABLE_DOCS`. Read the feature artifacts:

- `FEATURE_DIR/spec.md`, `plan.md`, `tasks.md`, `data-model.md`, `research.md`, `quickstart.md`, and `contracts/capture.md` when present
- `.specify/memory/constitution.md` when present
- `artifacts/verification.md`, `artifacts/environment.md`, and all experiment directories referenced by them
- `thesis/` if it already exists

Then enforce these gates:

1. **Implementation gate**: Inspect every checkbox in `FEATURE_DIR/tasks.md`. If any task is still unchecked (`- [ ]`), STOP. Do not create or modify thesis files. Report the exact unchecked task IDs and the missing implementation or evidence they depend on. The only exception is when the user explicitly asks for a draft skeleton with placeholders; in that case every missing measurement must be labelled `待实测` and no result may be invented.
2. **Evidence gate**: Verify the evidence required by `quickstart.md` and `spec.md` exists and is complete for the feature scope, including `artifacts/us1/`, `artifacts/us2/`, and `artifacts/us3/` when corresponding tasks are complete, plus the recorded XSA/bitstream, Linux image/boot evidence, and performance measurements. If required evidence is missing, STOP and list the missing paths and tests.
3. **Traceability gate**: Confirm every functional requirement (`FR-###`) and success criterion (`SC-###`) has a source or evidence reference in the repository. If any cannot be traced, report the gap and do not write claims about it.
4. **No fabrication**: Treat `artifacts/verification.md` and the underlying experiment files as the only source for measured values. If a value is absent, write `待实测` with the missing test named; never calculate or estimate a measured result from expectations.

## Thesis Writing Process

When and only when all gates pass:

1. **Extract the evidence inventory**:
   - Create an internal table: `requirement -> task(s) -> implementation files -> evidence path -> evidence level (RTL simulation / Vivado synthesis-implementation / Linux build / offline test / board measurement)`.
   - Include hardware parameters from `design_spec.json`, `hardware/bd/`, timing reports, and SDT/device-tree files.
   - Include software interfaces from `contracts/capture.md`, `data-model.md`, and the Linux/host source paths.
   - Include exact commands and versions from `artifacts/environment.md`.

2. **Determine the thesis structure**. Use the user-provided school template when supplied. Otherwise use this default Chinese engineering-thesis structure:

   1. 摘要（中文）与 Abstract（英文）
   2. 第 1 章 绪论：研究背景、工程意义、国内外相关方法、本文工作与章节安排
   3. 第 2 章 系统总体方案：需求分析、指标约束、系统架构、数据流与模块划分
   4. 第 3 章 PL 采集与触发核设计：RTL 架构、确定性信号源、阈值触发标记、AXI4-Stream 分帧、Lite MMIO 与验证
   5. 第 4 章 PS7 与 AXI DMA 硬件集成：PS7 板级配置、AXI DMA S2MM SG、PS HP DDR 通路、中断、地址映射与实现结果
   6. 第 5 章嵌入式 Linux 驱动与设备树：DMAengine 客户端、缓冲区所有权、字符设备 UAPI、设备树与 EDF 机器配置
   7. 第 6 章板端应用与主机软件：会话控制、触发窗口、UDP 数据帧、接收校验、事件提交与绘图
   8. 第 7 章系统测试与结果分析：仿真、综合实现、软件测试、镜像验证、连续采集、跨块触发、故障恢复和性能测试
   9. 第 8 章总结与展望：完成内容、限制、未测项与改进方向
   10. 参考文献、致谢与附录（命令、接口表、证据索引）

3. **Write with evidence discipline**:
   - Cite concrete repository paths and artifact files for claims. Use relative links in Markdown.
   - Separate **设计目标**、**已实测结果** and **未测项**; do not present targets as measured results.
   - For board-dependent items that have no board evidence, write `待实测` only when the user approved a skeleton draft; otherwise stop at the evidence gate.
   - Generate tables for requirements traceability, interface registers/frames, hardware address map, test matrix, and measured performance when data exists.
   - Only create figures/plots from existing artifact JSON/CSV data using scripts; never fabricate a curve or screenshot.
   - Preserve any manually edited thesis prose; put generated sections behind clear headings or separate files and avoid destructive overwrites.

4. **Output**:
   - Default output directory: `thesis/`.
   - Create `thesis/main.md` as the master document and chapter files when using the default structure, or follow the user's template path and format.
   - Include `thesis/evidence-index.md` mapping every thesis claim and table to source/evidence paths.
   - If a university template is supplied, follow its chapter names, citation format, and formatting constraints; convert Markdown to the requested format only through tools available in the environment and report any conversion limits.

5. **Final self-check**:
   - Every numeric result is traceable to a repository file or is explicitly marked `待实测`.
   - Every `FR-###` and `SC-###` appears in the traceability table.
   - No unchecked task or missing artifact is silently hidden.
   - Report created/changed files and any remaining limitations.

## Mandatory Post-Execution Hooks

If `.specify/extensions.yml` exists and registers `hooks.after_thesis`, handle them with the same enabled/condition rules as the pre-execution hooks and report the result. If no hooks are registered, skip silently.

## Done When

- All implementation and evidence gates passed (or the user explicitly requested a labelled draft skeleton).
- Thesis files exist under the chosen output directory.
- `thesis/evidence-index.md` links claims to source/evidence files.
- The completion report names the files written, evidence used, and any remaining `待实测` items.
