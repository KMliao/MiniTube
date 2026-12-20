import { readFile } from 'node:fs/promises'
import { createHash } from 'node:crypto'
import { setTimeout as wait } from 'node:timers/promises'

const titles = ['霓虹旋臂', '无限海岸线', '暮色日轮', '三角形的秘密', '蓝色潮汐', '分形星云']
const authors = ['demo', 'orbit', 'prism']
async function api(path, token, body, allowed = []) {
  const res = await fetch('http://api:8081/api/v1' + path, {
    method: body ? 'POST' : 'GET',
    headers: { 'Content-Type': 'application/json', ...(token && {Authorization: 'Bearer ' + token}) },
    body: JSON.stringify(body), signal: AbortSignal.timeout(30000)
  })
  const text = await res.text()
  if (!res.ok && !allowed.includes(res.status)) throw Error(path + ' ' + res.status + ' ' + text.slice(0,200))
  return text && JSON.parse(text)
}

async function account(username) {
  const info = { username, password: 'Demo123456' }
  await api('/users/register', null, info, [409])
  return api('/users/login', null, info)
}

async function publish(token, title, number) {
  const existing = (await api('/videos/mine/ready', token)).videos?.find(v => v.title === title)
  if (existing) return existing.id
  const file = await readFile('/media/' + number + '.mp4')
  const task = (await api('/videos/mine/tasks', token)).tasks?.find(v => v.title === title && v.status !== 'failed')
  const video = task || await api('/videos/upload', token, {
    title, description: '光影实验室 · 第 ' + number + ' 期', file_size: file.length,
    file_sha256: createHash('sha256').update(file).digest('hex')
  })
  const base = '/videos/' + video.id
  if (video.status === 'uploading') {
    const request = { part_numbers: [1] }
    const {parts} = await api(base + '/parts/urls', token, request)
    const result = await fetch(parts[0].url, {method:'PUT',body:file})
    if (!result.ok) throw Error('Upload ' + result.status)
    await api(base + '/complete', token, request)
  }
  for (let i=0;i<90;i++) {
    await wait(1000)
    if ((await api('/videos/mine/ready', token)).videos?.some(v=>v.id===video.id)) return video.id
  }
  throw Error('Transcoding timeout: ' + video.id)
}

const users = []
for (const name of authors) users.push(await account(name))
const [demo] = users
for (const {user} of users.slice(1)) await api('/users/'+user.id+'/follow',demo.token,{},[409])
for (let i=0;i<titles.length;i++) {
  const owner=users[i%3]
  const id=await publish(owner.token, titles[i], i+1)
  const base='/videos/'+id
  if (i%2) await api(base+'/like', demo.token,{},[409])
  if (i===1 || i===2) await api(base+'/favorite',demo.token,{},[409])
  const content='光影实验室 · '+titles[i]+'，这一段适合循环播放。'
  if (!(await api(base+'/comments',demo.token)).comments?.some(c=>c.content===content))
    await api(base+'/comments',demo.token,{content})
  console.log('Ready:',id,titles[i])
}
for (const feed of ['following','recommend','favorites','hot']) {
  for (let n=0;n<30;n++) {
    if ((await api('/feed/'+feed,demo.token)).feed?.length) break
    if(n===29) throw Error('Empty feed: '+feed)
    await wait(1000)
  }
}
console.log('MiniTube ready: http://localhost:8188')
