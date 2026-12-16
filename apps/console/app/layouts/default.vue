<script setup lang="ts">
const { me, site } = useSession()
const { shownAt } = useLive()
</script>

<template>
  <div class="shell">
    <a class="skip" href="#main">跳到主要內容</a>
    <header class="navbar">
      <strong class="brand">Operational Decision Intelligence Platform</strong>
      <label class="site">
        <span class="sr">據點</span>
        <select v-model="site" :disabled="!me || me.sites.length < 2">
          <option v-for="s in me?.sites ?? []" :key="s.id" :value="s.id">{{ s.name }}</option>
        </select>
      </label>
      <span class="navbar-right">
        <span v-if="shownAt" class="top-time">資料時間 <AppTime :at="shownAt" seconds /></span>
        <LiveMode />
        <span class="user">{{ me?.user ?? '' }}</span>
      </span>
    </header>
    <div class="body">
      <nav class="sidebar" aria-label="主要頁面">
        <h2>戰情室</h2>
        <NuxtLink to="/">總覽</NuxtLink>
        <NuxtLink v-if="site" :to="{ path: '/wallboard', query: { site } }">唯讀大螢幕</NuxtLink>
        <template v-if="me?.sites.some(s => s.can_list_work_orders)">
          <h2>資料</h2>
          <NuxtLink to="/ontology">Ontology</NuxtLink>
          <NuxtLink to="/objects">Object Explorer</NuxtLink>
          <NuxtLink v-if="me.can_view_sources" to="/sources">資料健康</NuxtLink>
          <h2>建置</h2>
          <NuxtLink to="/actions">Action Explorer</NuxtLink>
        </template>
        <template v-else-if="me?.can_view_sources">
          <h2>資料</h2>
          <NuxtLink to="/sources">資料健康</NuxtLink>
        </template>
      </nav>
      <main id="main" tabindex="-1">
        <slot />
      </main>
    </div>
  </div>
</template>
