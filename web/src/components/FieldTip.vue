<script setup lang="ts">
// 表单项的说明图标：鼠标悬停显示简短建议，内容过长时自动换行并限制宽度，避免超出窗体。
defineProps<{ content: string }>()
</script>

<template>
  <el-tooltip :content="content" placement="top" popper-class="field-tip-popper" :show-after="120">
    <span class="field-tip" tabindex="0" role="note">?</span>
  </el-tooltip>
</template>

<style scoped>
.field-tip {
  display: inline-grid;
  place-items: center;
  width: 14px;
  height: 14px;
  margin-left: var(--g-space-1);
  border: 1px solid var(--el-border-color);
  border-radius: 50%;
  color: var(--el-text-color-secondary);
  font-size: var(--g-fs-xs);
  line-height: 1;
  cursor: help;
  vertical-align: middle;
  flex: none;
}
.field-tip:hover {
  color: var(--el-color-primary);
  border-color: var(--el-color-primary);
}
</style>

<style>
/* popper 挂在 body 上，需要在非 scoped 样式里限制宽度与换行 */
.field-tip-popper.el-popper {
  max-width: min(320px, calc(100vw - 32px));
  white-space: normal;
  word-break: break-word;
  line-height: 1.5;
  font-size: var(--g-fs-sm);
}
</style>
