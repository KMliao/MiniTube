import { fileURLToPath, URL } from 'node:url'
import { defineConfig, loadEnv } from 'vite'
import vue from '@vitejs/plugin-vue'

export default defineConfig(({ mode }) => {
  const env = loadEnv(mode, '.', '')
  const apiTarget = env.VITE_API_TARGET || 'http://localhost:8081'
  const storageTarget = env.VITE_STORAGE_TARGET || 'http://127.0.0.1:8333'

  return {
    plugins: [vue()],
    resolve: {
      alias: {
        '@': fileURLToPath(new URL('./src', import.meta.url)),
      },
    },
    server: {
      port: 5173,
      proxy: {
        // 后端 API。开发期走同源代理，直接绕开后端尚未配置的 CORS。
        '/api': {
          target: apiTarget,
          changeOrigin: true,
          configure(proxy) {
            // 播放/封面接口会 302 到对象存储。把绝对地址重写成同源 /s3/...，
            // 让 <video>/<img> 也走下面的存储代理，避免浏览器直连 S3 时的 CORS/代理问题。
            proxy.on('proxyRes', (proxyRes) => {
              const location = proxyRes.headers.location
              if (typeof location === 'string' && location.startsWith(storageTarget)) {
                proxyRes.headers.location = `/s3${location.slice(storageTarget.length)}`
              }
            })
          },
        },
        // 对象存储分片直传代理。
        // 后端签发的是 http://127.0.0.1:8333/... 的预签名 URL，
        // 浏览器请求 /s3/... 时由 Vite 去掉 /s3 前缀转发，Host 保持对象存储地址，
        // 因此 SigV4 签名仍然有效，同时浏览器看到的是同源请求，不需要给桶配 CORS。
        '/s3': {
          target: storageTarget,
          changeOrigin: true,
          rewrite: (path) => path.replace(/^\/s3/, ''),
        },
      },
    },
  }
})
