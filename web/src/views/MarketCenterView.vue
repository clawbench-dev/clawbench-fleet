<script setup lang="ts">
/**
 * 应用中心：顶部模块「应用中心」下的页面。四个市场（应用 / Skill / MCP /
 * 工作流）由左侧侧边栏的一级菜单切换（见 navigation.ts），这里只按路由参数
 * 渲染对应的市场页，页面内不再有第二层菜单。
 */
import { computed } from 'vue'
import { useRoute } from 'vue-router'
import MarketKindView, { type MarketKind } from './MarketKindView.vue'

const kinds: MarketKind[] = ['apps', 'skills', 'mcp', 'workflows']

const route = useRoute()

const active = computed<MarketKind>(() => {
  const raw = String(route.params.kind || '')
  return (kinds as string[]).includes(raw) ? (raw as MarketKind) : 'apps'
})
</script>

<template>
  <!-- 每种资源一个独立实例：切换市场时整块重新加载，列表/表单状态互不串。 -->
  <MarketKindView :key="active" :kind="active" />
</template>
