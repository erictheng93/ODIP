export default defineEventHandler(async (event) => {
  if (useRuntimeConfig(event).apiOrigin) {
    setResponseStatus(event, 404)
    return ''
  }
  return mockControl(await readBody(event))
})
