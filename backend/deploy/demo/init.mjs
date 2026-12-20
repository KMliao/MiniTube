import { randomBytes } from 'node:crypto'
import { writeFileSync } from 'node:fs'

const settings = {
  MYSQL_USER: 'studio',
  MYSQL_DATABASE: 'minitube',
  RABBITMQ_USER: 'studio',
  STORAGE_PUBLIC_ENDPOINT: 'http://storage:8333',
  APP_TRUSTED_PROXIES: '172.29.73.254/32',
}
for (const key of ['MYSQL_PASSWORD', 'MYSQL_ROOT_PASSWORD', 'JWT_SECRET',
                   'REDIS_PASSWORD', 'RABBITMQ_PASSWORD', 'S3_ACCESS_KEY', 'S3_SECRET_KEY']) {
  settings[key] = randomBytes(key === 'S3_ACCESS_KEY' ? 10 : 24).toString('hex')
}
const env = Object.entries(settings).map(([key, value]) => key + '=' + value).join('\n')
writeFileSync('/deploy/.env.demo', env + '\n', {flag: 'wx', mode: 0o600})
console.log('Generated local service settings.')
