<script setup lang="ts">
const { me, site } = useSession()
const { shownAt } = useLive()
</script>

<template>
  <div class="shell">
    <a class="skip" href="#main">跳到主要內容</a>
    <header class="top">
      <div class="top-row">
        <strong class="brand">戰情室</strong>
        <label class="site">
          <span class="sr">據點</span>
          <select v-model="site" :disabled="!me || me.sites.length < 2">
            <option v-for="s in me?.sites ?? []" :key="s.id" :value="s.id">{{ s.name }}</option>
          </select>
        </label>
        <span v-if="shownAt" class="top-time">資料時間 <AppTime :at="shownAt" seconds /></span>
        <LiveMode />
        <span class="user">{{ me?.user ?? '' }}</span>
      </div>
      <nav class="nav" aria-label="主要頁面">
        <NuxtLink to="/">總覽</NuxtLink>
        <NuxtLink v-if="me?.can_view_sources" to="/sources">資料健康</NuxtLink>
      </nav>
    </header>
    <main id="main" tabindex="-1">
      <slot />
    </main>
  </div>
</template>
