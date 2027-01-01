import { test } from 'node:test'
import assert from 'node:assert/strict'
import { execFileSync, spawn } from 'node:child_process'
import { createHash, randomBytes } from 'node:crypto'
import { mkdtemp, writeFile, readFile, rm } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { createServer } from 'node:net'
import { createServer as createHTTPServer, request } from 'node:http'
import { once } from 'node:events'
import { setTimeout as delay } from 'node:timers/promises'
import { chromium } from 'playwright-core'

const secret = () => randomBytes(32).toString('hex')
async function eventually(fn) {
  for (let i = 0; i < 100; i++) {
    if (await fn()) return
    await delay(50)
  }
  throw Error('condition did not become true')
}
async function stop(child) {
  if (child && child.exitCode === null && child.signalCode === null) {
    const exit = once(child, 'exit')
    child.kill()
    await exit
  }
}
// Keep the Hub on loopback. The MCP SDK checks the Host header on
// loopback connections, so send the upstream host just like a local proxy.
async function proxyConsole(t, port) {
  const server = createHTTPServer((req, res) => {
    const upstream = request(
      {
        hostname: '127.0.0.1',
        port,
        method: req.method,
        path: req.url,
        headers: { ...req.headers, host: '127.0.0.1:' + port },
      },
      (response) => {
        res.writeHead(response.statusCode, response.headers)
        response.pipe(res)
      },
    )
    upstream.on('error', () => res.destroy())
    res.on('close', () => upstream.destroy())
    req.pipe(upstream)
  })
  server.listen(0, '127.0.0.1')
  await once(server, 'listening')
  t.after(() => server.close())
  return 'http://console.test:' + server.address().port
}

for (const allowHTTP of [false, true]) {
  const name = allowHTTP ? 'explicit HTTP opt-in' : 'secure context by default'
  test('embedded console: ' + name, { timeout: 90000 }, (t) => exerciseConsole(t, allowHTTP))
}

async function exerciseConsole(t, allowHTTP) {
  const tmp = await mkdtemp(join(tmpdir(), 'revmcp-web-'))
  const portPicker = createServer().listen(0, '127.0.0.1')
  await once(portPicker, 'listening')
  const port = portPicker.address().port
  const host = '127.0.0.1:' + port
  const base = 'http://' + host
  portPicker.close()
  await once(portPicker, 'close')
  const config = join(tmp, 'hub.yaml'),
    admin = secret()
  const audit = join(tmp, 'audit.jsonl')
  await writeFile(
    config,
    `listen: "${host}"
agent_signing_secret: "${secret()}"
audit_log_path: "${audit}"
management:
  console: true${allowHTTP ? '\n  allow_insecure_http: true' : ''}
  hub_url: "${base}"
  admin_token_sha256: "${createHash('sha256').update(admin).digest('hex')}"
tokens:
  mcp_signing_secret: "${secret()}"
  state_path: "channels.json"
  profiles:
    single:
      target: "test-01"
`,
    { mode: 0o600 },
  )
  const hub = spawn(process.env.REVMCP_HUB_BIN, ['serve', '--config', config])
  let agent, browser, reader
  t.after(async () => {
    await browser?.close()
    await stop(reader)
    await stop(agent)
    await stop(hub)
    await rm(tmp, { recursive: true, force: true })
  })
  await eventually(() =>
    fetch(base + '/healthz')
      .then((r) => r.ok)
      .catch(() => false),
  )
  // Exercise a genuinely non-secure browser origin without opening a
  // non-loopback listener or sending credentials outside this machine.
  const external = await proxyConsole(t, port)
  browser = await chromium.launch({
    executablePath: process.env.CHROMIUM_PATH || undefined,
    args: ['--host-resolver-rules=MAP console.test 127.0.0.1', '--no-proxy-server'],
  })
  const page = await browser.newPage({
    viewport: allowHTTP ? { width: 1024, height: 768 } : { width: 1440, height: 900 },
  })
  // Use the origin-private file system to exercise real writable streams without a native dialog.
  await page.addInitScript((fallback) => {
    Object.defineProperty(window, 'showSaveFilePicker', {
      value: fallback
        ? undefined
        : async () => (await navigator.storage.getDirectory()).getFileHandle('received', { create: true }),
    })
  }, allowHTTP)
  page.setDefaultTimeout(5000)
  const errors = []
  page.on('pageerror', (e) => errors.push(e.message))
  page.on('console', (msg) => {
    if (msg.type() === 'error' && msg.text().includes('Content Security Policy')) errors.push(msg.text())
  })
  const button = (name, owner = page) => owner.getByRole('button', { name, exact: true })
  const click = async (name, owner) => button(name, owner).click()
  const field = (name) => page.getByLabel(name, { exact: true })
  const snap = async (name) => {
    if (process.env.WEB_SCREENSHOTS)
      await page.screenshot({
        path: join(process.env.WEB_SCREENSHOTS, (allowHTTP ? 'http-' : '') + name + '.png'),
        fullPage: true,
      })
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true)
  }
  const login = async (token, role = '管理员') => {
    await click(role)
    await page.locator('input[type=password]').fill(token)
    await click('登录')
  }
  const api = async (path, token, method = 'GET', body) => {
    const res = await fetch(base + path, {
      method,
      headers: { Authorization: 'Bearer ' + token, 'Content-Type': 'application/json' },
      body: body && JSON.stringify(body),
    })
    assert.equal(res.ok, true, 'unexpected status ' + res.status)
    return res.json()
  }
  await page.goto(external + '/console/')
  assert.equal(await page.evaluate(() => window.isSecureContext), false)
  if (allowHTTP) {
    await page.getByText(/当前使用 HTTP/).waitFor()
    assert.equal(await page.evaluate(() => !!crypto.subtle || !!navigator.clipboard), false)
  } else {
    const expectBlocked = async () => {
      await page.getByText(/请通过 HTTPS/).waitFor()
      assert.ok(await page.locator('input[type=password]').isDisabled())
      assert.ok(await button('登录').isDisabled())
    }
    await expectBlocked()
    // A missing endpoint, an error or a truthy string must never opt in.
    for (const reply of [
      { status: 404 },
      { status: 500, json: { allow_insecure_http: true } },
      { json: { allow_insecure_http: 'true' } },
    ]) {
      await page.route('**/console/api/settings', (route) => route.fulfill(reply), { times: 1 })
      await page.reload()
      await expectBlocked()
    }
    await page.goto(base + '/console/')
    assert.equal(await page.evaluate(() => window.isSecureContext), true)
  }
  await button('登录').waitFor()
  await snap('login')
  await login('invalid')
  await page.getByRole('alert').waitFor()
  await login(admin)
  await page.getByText('创建第一个渠道').waitFor()
  await snap('empty')
  await click('新建渠道')
  await field('渠道名称').fill('sandbox')
  await field('目标规则').fill('test-*')
  await page.getByRole('combobox', { name: /Agent 最高模式/ }).selectOption('full')
  await field('exec:full').check()
  await snap('create')
  await click('签发凭证')
  await button('复制注册凭证').waitFor()
  if (allowHTTP) {
    await click('复制注册凭证')
    await page.getByText('注册凭证已复制').waitFor()
    assert.equal(await page.locator('.copy-buffer').count(), 0)
  }
  const issued = await api('/admin/channels/sandbox/reveal', admin, 'POST')
  assert.ok(!(await page.content()).includes(issued.enrollment_token))
  await field('目标 ID').fill('test-01')
  await page.getByText(/--target-id test-01/).waitFor()
  assert.ok(!(await page.content()).includes(issued.enrollment_token))
  await snap('guide')
  await page.getByText(/运行限制/).click()
  await page.getByRole('combobox', { name: 'Agent 自动退出' }).selectOption('1h')
  await field('允许读取的路径').fill('relative/*')
  await page.getByText('读取路径需要使用绝对路径。').waitFor()
  assert.equal(await button('复制命令').count(), 0)
  const rule = "/tmp/owner's dir/$USER/*"
  await field('允许读取的路径').fill(rule)
  await field('Agent 可访问的 Hub 地址').fill('https://[::1]:9443')
  const snippet = await page.locator('.snippet pre').textContent()
  // Inspect the resulting Bash arguments without starting another Agent.
  const args = execFileSync('bash', ['-c', snippet.replace('./revmcp-agent-linux-amd64', "printf '%s\\n'")], {
    env: { PATH: process.env.PATH, USER: 'tester' },
    cwd: tmp,
    input: 'fake-token\n',
    encoding: 'utf8',
  })
  assert.deepEqual(args.trim().split('\n'), [
    '--hub',
    'wss://[::1]:9443/agent/ws',
    '--target-id',
    'test-01',
    '--mode',
    'readonly',
    '--ttl',
    '1h',
    '--allow-path',
    rule,
  ])
  await click('配置 MCP 客户端')
  await button('复制MCP Bearer').waitFor()
  await page.getByText(/mcp\/test-01/).waitFor()
  assert.equal(
    JSON.parse(await page.locator('.snippet pre').textContent()).mcpServers.revmcp.url,
    (allowHTTP ? external : base) + '/mcp/test-01',
  )
  assert.ok(!(await page.content()).includes(issued.mcp_bearer))
  await click('启动 Agent')
  await page.getByText(/--target-id test-01/).waitFor()
  await click('关闭')
  await snap('admin')
  await click('超管 MCP 密钥')
  await click('生成密钥')
  const keyField = page.getByLabel('新密钥')
  const firstKey = await keyField.inputValue()
  assert.ok(firstKey.startsWith('revmcp-super-v1.'))
  if (!allowHTTP)
    await page.context().grantPermissions(['clipboard-read', 'clipboard-write'], { origin: base })
  await click('复制密钥')
  await page.getByText('密钥已复制').waitFor()
  if (!allowHTTP)
    assert.ok(await page.evaluate(async (key) => (await navigator.clipboard.readText()) === key, firstKey))
  await click('已保存')
  await page.getByRole('combobox', { name: /授权渠道/ }).selectOption({ index: 1 })
  await click('授予临时执行权限')
  await button('撤销执行授权').waitFor()
  const superPath = '/admin/super-mcp'
  const { fingerprint, grant_id } = await api(superPath, admin)
  assert.ok(grant_id)
  await api(superPath, admin, 'POST', { action: 'withdraw', fingerprint, grant_id })
  const replacement = await api(superPath, admin, 'POST', {
    action: 'grant',
    fingerprint,
    channel: issued.channel,
    mcp_revision: issued.mcp_revision,
  })
  const conflict = page.waitForResponse((r) => r.url().endsWith(superPath))
  await click('撤销执行授权')
  assert.equal((await conflict).status(), 409)
  assert.equal((await api(superPath, admin)).grant_id, replacement.grant_id)
  await click('关闭')
  await click('超管 MCP 密钥')
  await click('撤销执行授权')
  await button('授予临时执行权限').waitFor()
  await click('关闭')
  await click('超管 MCP 密钥')
  await click('轮换密钥')
  await click('确认轮换')
  assert.ok((await keyField.inputValue()) !== firstKey)
  await click('关闭')
  const state = await api('/admin/super-mcp', admin)
  assert.ok(state.fingerprint && !state.token)
  const denied = await fetch(base + '/admin/super-mcp', {
    headers: { Authorization: 'Bearer ' + issued.mcp_bearer },
  })
  assert.equal(denied.status, 401)
  await click('超管 MCP 密钥')
  await click('停用密钥')
  await click('确认停用')
  await button('生成密钥').waitFor()
  await click('关闭')
  const startAgent = () =>
    spawn(
      process.env.REVMCP_AGENT_BIN,
      [
        '--hub',
        'ws://' + host + '/agent/ws',
        '--target-id',
        'test-01',
        '--mode',
        'full',
        '--allow-path',
        tmp,
        '--ttl',
        '2m',
      ],
      {
        env: {
          PATH: process.env.PATH,
          REVMCP_TRANSFER_DIR: join(tmp, 'transfer-state'),
          REVMCP_ENROLL_TOKEN: issued.enrollment_token,
        },
      },
    )
  agent = startAgent()
  await eventually(async () => (await api('/console/api/overview', admin)).targets.length === 1)
  const snapshot = await api('/console/api/overview', admin)
  assert.equal(snapshot.targets[0].protocol, 2)
  assert.notEqual(snapshot.targets[0].version, snapshot.version)
  await click('刷新')
  await page.locator('tbody').getByText('1 台', { exact: true }).waitFor()
  await field('搜索渠道').fill('test-01')
  await button('管理').waitFor()
  await field('筛选最高模式').selectOption('readonly')
  await page.getByText('没有匹配的渠道').waitFor()
  await click('清除筛选')
  await page.getByRole('button', { name: /凭证失效/ }).click()
  await page.getByText('没有匹配的渠道').waitFor()
  await click('清除筛选')
  await page.getByRole('button', { name: /有主机在线/ }).click()
  await button('管理').waitFor()
  await page.getByRole('button', { name: /在线主机/ }).click()
  await page
    .locator('tbody')
    .getByText(/RPC 2$/)
    .waitFor()
  await snap('hosts')
  await field('搜索主机').fill('sandbox')
  if (allowHTTP) {
    await click('打开主机')
    await page
      .locator('dialog')
      .getByText(/test-01/)
      .waitFor()
  } else {
    await click('渠道与凭证')
    await click('管理')
    await snap('detail')
    await click('进入渠道', page.getByRole('dialog'))
  }
  const confirmSwitch = button('确认切换到渠道')
  await page.locator('dialog input').fill('other')
  assert.ok(await confirmSwitch.isDisabled())
  await page.locator('dialog input').fill('sandbox')
  const switching = page.waitForResponse((r) => r.url().endsWith('/sandbox/reveal/mcp'))
  await confirmSwitch.click()
  const credential = await (await switching).json()
  assert.ok(credential.mcp_bearer === issued.mcp_bearer && !credential.enrollment_token)
  if (!allowHTTP) {
    await field('搜索主机').fill('test-01')
    await click('打开主机')
  }
  const output = page.locator('.terminal')
  await page.getByText('CPU 核心').waitFor()
  await snap('workspace')
  assert.ok((await page.locator('meter').count()) > 0)
  await page.locator('summary').click()
  await page.locator('pre').filter({ hasText: '<remote_output target="test-01"' }).waitFor()
  await click('进程')
  await page.getByRole('heading', { name: /匹配 .* 个进程/ }).waitFor()
  await field('进程筛选').fill('no-such-process-' + secret())
  await click('查询前 20 项')
  await page.getByText('没有匹配的进程').waitFor()
  await click('监听端口')
  await page.getByRole('heading', { name: /监听端口与 UDP/ }).waitFor()
  await field('筛选监听端口').fill('no-such-port')
  await page.getByText('没有匹配的端口').waitFor()
  await field('筛选监听端口').fill(String(port))
  await page
    .getByRole('cell', { name: String(port), exact: true })
    .first()
    .waitFor()
  await click('文件传输')
  const path = join(tmp, 'sample.txt')
  const data = Buffer.from('<img src=x onerror=alert(1)> web-marker\n'.repeat(120))
  await field('远端文件绝对路径').fill(path)
  await page
    .locator('input[type=file]')
    .setInputFiles({ name: 'file.txt', mimeType: 'text/plain', buffer: data })
  await click('上传文件')
  await click('确认上传文件')
  await output.filter({ hasText: '上传成功' }).waitFor()
  assert.deepEqual(await readFile(path), data)
  await click('上传文件')
  await click('确认上传文件')
  await page.getByRole('alert').waitFor()
  async function checkDownload(expected) {
    const waiting = allowHTTP ? page.waitForEvent('download', { timeout: 20000 }) : null
    await click('下载文件')
    await output.filter({ hasText: '下载校验通过 · ' + expected.length }).waitFor({ timeout: 20000 })
    if (waiting) assert.deepEqual(await readFile(await (await waiting).path()), expected)
    else {
      const digest = await page.evaluate(async () => {
        const handle = await (await navigator.storage.getDirectory()).getFileHandle('received')
        return Array.from(
          new Uint8Array(await crypto.subtle.digest('SHA-256', await (await handle.getFile()).arrayBuffer())),
        )
      })
      assert.deepEqual(Buffer.from(digest), createHash('sha256').update(expected).digest())
    }
  }
  await checkDownload(data)
  // An incompressible transfer exercises the Blob download limit and
  // SHA-256 path, the request size limit, and explicit replacement.
  const random = randomBytes(10_000_000)
  await page
    .locator('input[type=file]')
    .setInputFiles({ name: 'sample.bin', mimeType: 'application/octet-stream', buffer: random })
  await page.getByRole('checkbox', { name: /允许覆盖/ }).check()
  await click('上传文件')
  await click('确认上传文件')
  await output.filter({ hasText: '上传成功 · 10000000' }).waitFor({ timeout: 20000 })
  assert.equal(await page.getByRole('checkbox', { name: /允许覆盖/ }).isChecked(), false)
  await checkDownload(random)
  await writeFile(path, data)
  await click('日志')
  await field('日志绝对路径').fill(path)
  await click('读取尾部')
  await output.filter({ hasText: 'web-marker' }).waitFor()
  assert.equal(await output.locator('img').count(), 0)
  assert.equal((await output.innerText()).includes('<remote_output'), false)
  await field('正则表达式').fill('web-marker')
  await click('检索日志')
  await output.filter({ hasText: 'web-marker' }).waitFor()
  assert.match(await output.innerText(), /^\s*1\s+<img/)
  await click('原始响应')
  await output.filter({ hasText: '<remote_output target="test-01"' }).waitFor()
  await click('运行命令')
  await page.locator('textarea').fill('printf web-marker')
  await click('检查并运行')
  await click('确认运行命令')
  await output.filter({ hasText: 'web-marker' }).waitFor()
  assert.equal(await output.innerText(), 'web-marker')
  await page.getByText(/退出码 0/).waitFor()
  await click('原始响应')
  await output.filter({ hasText: 'duration_ms=' }).waitFor()
  await click('返回正文')
  await snap('command')
  await click('日志')
  assert.equal(await field('日志绝对路径').inputValue(), path)
  await click('运行命令')
  assert.equal(await page.locator('textarea').inputValue(), 'printf web-marker')
  await click('全部主机')
  if (!allowHTTP) assert.equal(await field('搜索主机').inputValue(), 'test-01')
  await click('打开主机')
  await page.getByText('CPU 核心').waitFor()
  await click('运行命令')
  assert.equal(await page.locator('textarea').inputValue(), '')
  await page.locator('textarea').fill('echo $$ > ' + tmp + '/pid; exec sleep 20')
  await click('检查并运行')
  await click('确认运行命令')
  await eventually(() =>
    readFile(join(tmp, 'pid'), 'utf8')
      .then(Boolean)
      .catch(() => false),
  )
  const pid = Number((await readFile(join(tmp, 'pid'), 'utf8')).trim())
  await click('取消操作')
  await eventually(() => {
    try {
      process.kill(pid, 0)
      return false
    } catch (e) {
      return e.code === 'ESRCH'
    }
  })
  await page.getByRole('alert').waitFor()
  if (!allowHTTP) {
    // A replacement with the very same ID, host, permissions and version
    // must never run a command prepared for the previous connection.
    await page.locator('textarea').fill('printf stale > ' + tmp + '/stale')
    await click('检查并运行')
    await stop(agent)
    await eventually(async () => (await api('/console/api/overview', admin)).targets.length === 0)
    agent = startAgent()
    await eventually(async () => (await api('/console/api/overview', admin)).targets.length === 1)
    const relisted = page.waitForResponse((r) => r.url() === base + '/mcp')
    await click('确认运行命令')
    await page.getByText(/已重新连接，操作已拒绝/).waitFor()
    await relisted
    await assert.rejects(readFile(join(tmp, 'stale')), { code: 'ENOENT' })
    await click('打开主机')
    await page.getByText('CPU 核心').waitFor()
    await click('运行命令')
    assert.equal(await page.locator('textarea').inputValue(), '')
  }
  await api('/admin/channels/sandbox/revoke/mcp', admin, 'POST')
  await click('刷新')
  await button('登录').waitFor()
  assert.deepEqual(await page.evaluate(() => [localStorage.length, sessionStorage.length, document.cookie]), [
    0,
    0,
    '',
  ])
  await snap('revoked')
  await login(admin)
  await page.getByRole('button', { name: /凭证失效/ }).click()
  assert.equal(await button('进入渠道').count(), 0)
  await click('管理')
  await page.locator('.credential').last().getByRole('button', { name: '轮换' }).click()
  await page.locator('dialog input').fill('sandbox')
  await click('确认轮换MCP 凭证')
  await button('复制MCP Bearer').waitFor()
  await click('关闭')
  await page.getByRole('button', { name: /在线主机/ }).click()
  await click('下线')
  await page.locator('dialog input').fill('test-01')
  await click('确认下线主机')
  await eventually(() => agent.exitCode === 0)
  await click('渠道与凭证')
  await click('管理')
  await click('删除渠道')
  await page.locator('dialog input').fill('sandbox')
  await click('确认删除渠道')
  await page.getByText('创建第一个渠道').waitFor()
  await click('新建渠道')
  await field('渠道名称').fill('readers')
  await page.getByRole('combobox', { name: /签发策略/ }).selectOption('single')
  await click('签发凭证')
  await button('复制注册凭证').waitFor()
  await click('关闭')
  const readOnly = await api('/admin/channels/readers/reveal', admin, 'POST')
  reader = spawn(
    process.env.REVMCP_AGENT_BIN,
    [
      '--hub',
      'ws://' + host + '/agent/ws',
      '--target-id',
      'test-01',
      '--mode',
      'readonly',
      '--allow-path',
      tmp,
      '--ttl',
      '2m',
    ],
    { env: { PATH: process.env.PATH, REVMCP_ENROLL_TOKEN: readOnly.enrollment_token } },
  )
  await eventually(async () =>
    (await api('/console/api/overview', admin)).targets.some((t) => t.channel === 'readers'),
  )
  if (!allowHTTP) {
    // Exercise a second page without creating extra credentials or Agent processes.
    const channels = Array.from({ length: 27 }, (_, i) => ({
      ...snapshot.channels[0],
      channel: 'fleet-' + i,
      connected_targets: ['node-' + i],
    }))
    const targets = channels.map((c) => ({
      ...snapshot.targets[0],
      channel: c.channel,
      target_id: c.connected_targets[0],
    }))
    await page.route(
      '**/console/api/overview',
      (r) => r.fulfill({ json: { ...snapshot, channels, targets } }),
      {
        times: 1,
      },
    )
    await click('刷新')
    await button('下一页').waitFor()
    const rows = page.locator('tbody tr')
    assert.equal(await rows.count(), 25)
    await click('下一页')
    assert.equal(await rows.count(), 2)
    await field('搜索渠道').fill('fleet-24')
    assert.equal(await rows.count(), 1)
    await page.getByRole('button', { name: /在线主机/ }).click()
    assert.equal(await rows.count(), 25)
    await field('搜索主机').fill('fleet-26')
    await rows.getByText('node-26').waitFor()
    await field('搜索主机').clear()
    await click('下一页')
    await click('刷新')
    await rows.getByText('readers').waitFor()
    assert.equal(await button('下一页').count(), 0)
  }
  await click('退出')
  await login(readOnly.mcp_bearer, '渠道用户')
  await click('打开主机')
  await page.getByText('CPU 核心').waitFor()
  assert.equal(await button('运行命令').count(), 0)
  await click('文件传输')
  assert.equal(await button('上传文件').count(), 0)
  await page.reload()
  await button('登录').waitFor()
  const log = await readFile(audit, 'utf8')
  for (const op of ['issue', 'rotate', 'grant', 'withdraw', 'disable'])
    assert.ok(log.includes('admin.super_mcp.' + op))
  const events = log.trim().split('\n').map(JSON.parse)
  const changes = events.filter((e) => e.args_redacted?.grant?.grant_id === replacement.grant_id)
  assert.deepEqual(
    changes.map((e) => e.tool),
    ['admin.super_mcp.grant', 'admin.super_mcp.withdraw'],
  )
  for (const e of changes) {
    assert.ok(e.channel_id)
    assert.equal(e.args_redacted.grant.until, replacement.until)
    assert.ok(e.args_redacted.grant.scopes.includes('exec:full'))
  }
  for (const v of [admin, firstKey, issued.enrollment_token, issued.mcp_bearer, 'web-marker'])
    assert.ok(!log.includes(v))
  assert.deepEqual(errors, [])
}
