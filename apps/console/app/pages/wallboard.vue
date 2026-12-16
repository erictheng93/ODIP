<script setup lang="ts">
// 唯讀大螢幕：只有指標，沒有任何按鈕、連結或鑽取。據點由網址 ?site= 指定。
// 大螢幕角色無權讀工單清單（授權矩陣），所以這裡不顯示明細，也就不會出現客戶或技師資料。
definePageMeta({ layout: false })
const route = useRoute()
const { data, error, load } = useDashboard(() => String(route.query.site ?? ''))
const { mode, shownAt } = useLive()
load()
</script>

<template>
  <main class="wall">
    <p v-if="mode === 'offline' && shownAt" class="wall-offline" role="alert">畫面停在 <AppTime :at="shownAt" seconds /></p>
    <header class="wall-head">
      <h1>Operational Decision Intelligence Platform</h1>
      <LiveMode />
    </header>
    <p v-if="error && noAccess(error)" class="wall-msg" data-empty="noaccess">找不到這個項目</p>
    <p v-else-if="error && !data" class="wall-msg" role="alert" data-empty="error">無法載入，請稍後再試<template v-if="error.trace_id">（追蹤碼 {{ error.trace_id }}）</template></p>
    <p v-else-if="!data" class="wall-msg" role="status">載入中</p>
    <template v-else>
      <p v-for="s in data.stale_sources" :key="s.source_id" class="wall-stale" role="alert" data-empty="stale">
        {{ sourceLabel(s.source_id) }} 資料停在 <AppTime :at="s.covered_at" />，超過 {{ threshold(s.threshold_seconds) }}未更新
      </p>
      <CardStrip :dashboard="data" plain />
    </template>
  </main>
</template>
