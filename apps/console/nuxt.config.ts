// 純前端 SPA。正式環境以 nuxt generate 產出靜態檔，由同源的 Go API 提供 /ops/v1。
// 本機沒有 NUXT_API_ORIGIN 時，server/ 內的模擬 API 會回應 /ops/v1；有設定時改為轉送。
export default defineNuxtConfig({
  compatibilityDate: '2025-07-15',
  ssr: false,
  telemetry: false,
  devtools: { enabled: false },
  css: ['~/assets/main.css'],
  app: { head: { htmlAttrs: { lang: 'zh-Hant-TW' }, title: 'Operational Decision Intelligence Platform' } },
  // NUXT_API_ORIGIN、NUXT_API_TOKEN：本機把 /ops/v1 轉送到 Go API，並代送開發用 bearer token。
  runtimeConfig: { apiOrigin: '', apiToken: '' },
})
