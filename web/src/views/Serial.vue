<template>
  <div>
    <h2>串口终端</h2>
    <el-alert type="info" :closable="false" style="margin-bottom: 12px"
      title="原始字节收发，可测试任意串口协议（如继电器控制帧）。同一串口同时只能被 Modbus 轮询或本终端打开；若打开失败，请先在连接管理中停用使用该串口的连接。" />

    <el-card shadow="never">
      <template #header>
        <div style="display: flex; align-items: center; gap: 12px">
          <span>串口参数</span>
          <el-tag :type="status.open ? 'success' : 'info'" size="small">
            {{ status.open ? '已打开' : '未打开' }}
          </el-tag>
          <span v-if="status.open" class="muted">
            {{ status.config.addr }} @ {{ status.config.baud }} {{ status.config.dataBits
            }}{{ status.config.parity }}{{ status.config.stopBits }}
          </span>
        </div>
      </template>
      <el-form inline>
        <el-form-item label="串口">
          <el-select v-model="form.addr" filterable allow-create default-first-option
            placeholder="选择或输入串口路径" style="width: 260px" :loading="loadingPorts"
            :disabled="status.open">
            <el-option v-for="p in ports" :key="p.path" :value="p.path"
              :label="p.name ? `${p.path}（${p.name}）` : p.path" />
          </el-select>
          <el-button style="margin-left: 8px" @click="loadPorts">刷新</el-button>
        </el-form-item>
        <el-form-item label="波特率">
          <el-select v-model="form.baud" style="width: 120px" :disabled="status.open">
            <el-option v-for="b in bauds" :key="b" :label="String(b)" :value="b" />
          </el-select>
        </el-form-item>
        <el-form-item label="数据位">
          <el-input-number v-model="form.dataBits" :min="5" :max="8" style="width: 100px" :disabled="status.open" />
        </el-form-item>
        <el-form-item label="校验">
          <el-select v-model="form.parity" style="width: 90px" :disabled="status.open">
            <el-option label="无 N" value="N" />
            <el-option label="偶 E" value="E" />
            <el-option label="奇 O" value="O" />
          </el-select>
        </el-form-item>
        <el-form-item label="停止位">
          <el-input-number v-model="form.stopBits" :min="1" :max="2" style="width: 100px" :disabled="status.open" />
        </el-form-item>
        <el-form-item>
          <el-button v-if="!status.open" type="primary" :loading="opening" @click="openPort">打开串口</el-button>
          <el-button v-else type="danger" @click="closePort">关闭串口</el-button>
        </el-form-item>
      </el-form>
      <el-text v-if="selectedPortHint" size="small" type="info">设备识别：{{ selectedPortHint }}</el-text>
      <br v-if="selectedPortHint" />
      <el-text v-if="status.lastError" type="danger" size="small">最近错误：{{ status.lastError }}</el-text>
    </el-card>

    <el-card shadow="never" style="margin-top: 16px">
      <template #header>
        <div style="display: flex; align-items: center; gap: 12px; flex-wrap: wrap">
          <span>收发日志</span>
          <el-text size="small" type="info">收 {{ status.rxBytes || 0 }} 字节 / 发 {{ status.txBytes || 0 }} 字节</el-text>
          <el-tag v-if="status.rxBytes > 0" type="success" size="small">已收到回包</el-tag>
          <el-tag v-else-if="status.txBytes > 0" type="warning" size="small">尚未收到回包</el-tag>
          <div style="flex: 1"></div>
          <el-switch v-model="autoScroll" active-text="自动滚动" size="small" />
          <el-button size="small" @click="clearLog">清空</el-button>
        </div>
      </template>
      <el-alert v-if="status.open && status.txBytes > 0 && status.rxBytes === 0" type="warning"
        :closable="false" show-icon style="margin-bottom: 12px"
        title="已发送数据，但还没有收到任何回包"
        description="很多低成本 USB 继电器（如部分 LCUS 型号）是单向只写的，不回包属正常。若设备本应回包，请检查：设备 TX → 适配器 RX 接线、TX/RX 是否接反、是否共地，以及波特率/校验位是否匹配。" />
      <div ref="logEl" class="serial-log">
        <div v-if="!frames.length" class="empty">暂无收发记录，打开串口后发送数据或等待设备上报</div>
        <div v-for="f in frames" :key="f.seq" class="line">
          <span class="ts">{{ fmtTs(f.time) }}</span>
          <span :class="['dir', f.dir]">{{ dirText[f.dir] || f.dir }}</span>
          <span v-if="f.hex" class="hex">{{ f.hex }}</span>
          <span v-if="f.text" class="text">{{ f.text }}</span>
          <span v-if="f.message" class="msg">{{ f.message }}</span>
        </div>
      </div>
    </el-card>

    <el-card shadow="never" style="margin-top: 16px">
      <template #header>
        <div style="display: flex; align-items: center; gap: 12px; flex-wrap: wrap">
          <span>设备指令</span>
          <el-select v-model="deviceType" class="device-select" style="width: 230px" @change="onTypeChange">
            <el-option v-for="t in deviceTypes" :key="t.id" :value="t.id" :label="t.label" />
          </el-select>
          <el-text size="small" type="info">{{ currentType.hint }}</el-text>
        </div>
      </template>

      <!-- LCUS 系列：4 字节十六进制帧 -->
      <template v-if="deviceType === 'lcus'">
        <el-form inline>
          <el-form-item label="通道">
            <el-input-number v-model="relayChannel" :min="1" :max="8" />
          </el-form-item>
          <el-form-item>
            <el-button type="success" :disabled="!status.open" @click="sendPreset(lcusFrame(relayChannel, 1))">
              吸合
            </el-button>
            <el-button type="warning" :disabled="!status.open" @click="sendPreset(lcusFrame(relayChannel, 0))">
              断开
            </el-button>
            <el-button :disabled="!status.open" @click="sendPreset('FF')">查询全部状态</el-button>
            <el-button :disabled="!status.open" @click="sendAll(1)">全部吸合</el-button>
            <el-button :disabled="!status.open" @click="sendAll(0)">全部断开</el-button>
          </el-form-item>
        </el-form>
        <el-divider style="margin: 6px 0 14px" />
        <div class="proto-intro">
          许多低成本继电器模块（如 LCUS-2）使用 <b>4 字节十六进制指令</b>：
          <code>[起始码] [通道号] [动作] [校验码]</code>
        </div>
        <el-descriptions :column="4" border size="small" style="margin-top: 10px">
          <el-descriptions-item label="起始码">
            <code>A0</code>
            <div class="proto-note">固定起始标志</div>
          </el-descriptions-item>
          <el-descriptions-item label="通道号">
            <code>{{ hex2(relayChannel) }}</code>
            <div class="proto-note">01 为第 1 路，第 2 路用 02</div>
          </el-descriptions-item>
          <el-descriptions-item label="动作">
            <code>01 / 00</code>
            <div class="proto-note">01 吸合，00 断开</div>
          </el-descriptions-item>
          <el-descriptions-item label="校验码（吸合时）">
            <code>{{ hex2(lcusChecksum(relayChannel, 1)) }}</code>
            <div class="proto-note">前三字节之和取低 8 位</div>
          </el-descriptions-item>
        </el-descriptions>
        <div class="proto-example">
          <div>
            当前第 {{ relayChannel }} 路：
            <code class="frame">{{ lcusFrame(relayChannel, 1) }}</code>
            <span class="muted">吸合</span>
            <code class="frame" style="margin-left: 16px">{{ lcusFrame(relayChannel, 0) }}</code>
            <span class="muted">断开</span>
          </div>
        </div>
        <el-alert type="info" :closable="false" show-icon style="margin-top: 12px"
          title="状态查询发送 FF；部分型号回复 CHx:ON/OFF 文本或 01/00 位图，也有型号只写不回，属正常现象。" />
      </template>

      <!-- 两字节简单继电器 -->
      <template v-else-if="deviceType === 'd0'">
        <el-form inline>
          <el-form-item>
            <el-button type="success" :disabled="!status.open" @click="sendPreset('D0 01')">吸合</el-button>
            <el-button type="warning" :disabled="!status.open" @click="sendPreset('D0 00')">断开</el-button>
          </el-form-item>
        </el-form>
        <el-alert type="info" :closable="false" show-icon
          title="两字节简单协议：D0 01 吸合、D0 00 断开，常见于部分 CH340 USB 继电器，单向只写不回包属正常。" />
      </template>

      <!-- Modbus RTU 继电器：FC5 写线圈 / FC1 读线圈，帧按参数现算 -->
      <template v-else-if="deviceType === 'modbus'">
        <el-form inline>
          <el-form-item label="从站号">
            <el-input-number v-model="mbUnit" :min="1" :max="247" />
          </el-form-item>
          <el-form-item label="线圈地址">
            <el-input-number v-model="mbCoil" :min="0" :max="65535" />
          </el-form-item>
          <el-form-item>
            <el-button type="success" :disabled="!status.open" @click="sendPreset(modbusFrame(5, 1))">
              吸合
            </el-button>
            <el-button type="warning" :disabled="!status.open" @click="sendPreset(modbusFrame(5, 0))">
              断开
            </el-button>
            <el-button :disabled="!status.open" @click="sendPreset(modbusFrame(1, 0))">读线圈</el-button>
          </el-form-item>
        </el-form>
        <el-divider style="margin: 6px 0 14px" />
        <div class="proto-intro">
          Modbus RTU 帧（CRC 现算）：<code>[从站] [功能码] [地址] [数据] [CRC]</code>。
          写线圈为 FC5（<code>FF 00</code> 吸合 / <code>00 00</code> 断开），读线圈为 FC1（数量 8）。
        </div>
        <div class="proto-example">
          <div>
            当前参数：
            <code class="frame">{{ modbusFrame(5, 1) }}</code>
            <span class="muted">吸合</span>
            <code class="frame" style="margin-left: 16px">{{ modbusFrame(5, 0) }}</code>
            <span class="muted">断开</span>
          </div>
        </div>
      </template>

      <!-- ESP-12E / ESP8266：AT 指令（文本，自动追加 \r\n） -->
      <template v-else-if="deviceType === 'esp12e'">
        <el-form inline>
          <el-form-item label="WiFi 名称">
            <el-input v-model="espSsid" placeholder="SSID" style="width: 180px" />
          </el-form-item>
          <el-form-item label="密码">
            <el-input v-model="espPass" type="password" show-password placeholder="开放网络留空"
              style="width: 160px" @keydown.enter.prevent="joinWifi" />
          </el-form-item>
          <el-form-item>
            <el-button type="primary" :disabled="!status.open || !espSsid" @click="joinWifi">连接 WiFi</el-button>
            <el-button :disabled="!status.open" @click="sendText('AT+CWJAP?')">查询连接</el-button>
            <el-button :disabled="!status.open" @click="sendText('AT+CWQAP')">断开 WiFi</el-button>
          </el-form-item>
        </el-form>
        <el-divider style="margin: 6px 0 14px" />
        <el-form inline>
          <el-form-item label="常用指令">
            <el-button size="small" :disabled="!status.open" @click="sendText('AT')">AT 测试</el-button>
            <el-button size="small" :disabled="!status.open" @click="sendText('AT+GMR')">查版本</el-button>
            <el-button size="small" :disabled="!status.open" @click="sendText('AT+CWMODE?')">查模式</el-button>
            <el-button size="small" :disabled="!status.open" @click="sendText('AT+CWMODE=1')">切 station 模式</el-button>
            <el-button size="small" :disabled="!status.open" @click="sendText('AT+RST')">重启</el-button>
            <el-button size="small" :disabled="!status.open" @click="sendText('AT+CIPSTATUS')">查连接状态</el-button>
            <el-button size="small" :disabled="!status.open" @click="sendText('AT+CIPSTA?')">查本机 IP</el-button>
          </el-form-item>
        </el-form>
        <el-alert type="info" :closable="false" show-icon
          title="ESP-12E 默认 115200 8N1；指令以文本发送并自动追加 \r\n"
          description="连接 WiFi（AT+CWJAP）最长约 15 秒无应答，成功返回 WIFI CONNECTED / WIFI GOT IP。若连不上路由器，先 AT+CWMODE=1 切到 station 模式。继电器控制需定制固件指令，可在下方「发送」用文本模式自由输入。" />
      </template>
    </el-card>

    <el-card shadow="never" style="margin-top: 16px">
      <template #header>发送</template>
      <el-form label-width="90px">
        <el-form-item label="格式">
          <el-radio-group v-model="sendForm.format">
            <el-radio value="hex">十六进制</el-radio>
            <el-radio value="text">文本</el-radio>
          </el-radio-group>
        </el-form-item>
        <el-form-item label="内容">
          <el-input v-model="sendForm.data" type="textarea" :rows="3" style="max-width: 720px"
            :placeholder="sendForm.format === 'hex' ? '如 A0 01 01 A2 或 01 03 00 00 00 01 84 0A' : '如 AT+ON'"
            @keydown.ctrl.enter.prevent="send" @keydown.meta.enter.prevent="send" />
        </el-form-item>
        <el-form-item label=" ">
          <el-checkbox v-model="sendForm.appendCrlf" :disabled="sendForm.format === 'hex'">
            追加 \r\n（仅文本模式）
          </el-checkbox>
          <el-button type="primary" :loading="sending" :disabled="!status.open" style="margin-left: 16px"
            @click="send">
            发送
          </el-button>
          <el-text size="small" type="info" style="margin-left: 12px">Ctrl/⌘ + Enter 快捷发送</el-text>
        </el-form-item>
      </el-form>
    </el-card>
  </div>
</template>

<script setup>
import { computed, nextTick, onMounted, onUnmounted, reactive, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { api } from '../api'

const bauds = [1200, 2400, 4800, 9600, 19200, 38400, 57600, 115200, 230400, 460800, 921600]
const dirText = { rx: '收', tx: '发', info: '提示', error: '错误' }

const ports = ref([])
const loadingPorts = ref(false)
const opening = ref(false)
const sending = ref(false)
const autoScroll = ref(true)
const logEl = ref(null)
const frames = ref([])
const status = reactive({
  open: false,
  config: {},
  rxBytes: 0,
  txBytes: 0,
  lastError: '',
})
const form = reactive({ addr: '', baud: 9600, dataBits: 8, parity: 'N', stopBits: 1 })
const sendForm = reactive({ data: '', format: 'hex', appendCrlf: false })
const relayChannel = ref(1)

// 设备指令目录：选择类型后按 hint 提示建议参数（串口未打开时自动带出波特率）。
const deviceTypes = [
  { id: 'lcus', label: 'LCUS 继电器', baud: 9600, hint: '4 字节十六进制帧，默认 9600 8N1' },
  { id: 'd0', label: '两字节简单继电器', baud: 9600, hint: 'D0 01 吸合 / D0 00 断开，默认 9600 8N1' },
  { id: 'modbus', label: 'Modbus RTU 继电器', baud: 9600, hint: 'FC5 写线圈 / FC1 读线圈，帧按参数现算' },
  { id: 'esp12e', label: 'ESP-12E / ESP8266（AT 指令）', baud: 115200, hint: 'AT 指令走文本模式，默认 115200 8N1' },
]
const deviceType = ref('lcus')
const currentType = computed(() => deviceTypes.find((t) => t.id === deviceType.value) || deviceTypes[0])

const mbUnit = ref(1)
const mbCoil = ref(0)
const espSsid = ref('')
const espPass = ref('')

function onTypeChange() {
  if (status.open) {
    if (status.config.baud !== currentType.value.baud) {
      ElMessage.warning(`当前串口已按 ${status.config.baud} 打开，${currentType.value.label} 建议 ${currentType.value.baud}`)
    }
    return
  }
  if (form.baud !== currentType.value.baud) {
    form.baud = currentType.value.baud
    ElMessage.info(`已按 ${currentType.value.label} 建议参数调整波特率为 ${currentType.value.baud}`)
  }
}

const selectedPortHint = computed(() => {
  const p = ports.value.find((p) => p.path === form.addr)
  return p ? (p.hint || p.name) : ''
})

let es = null
// lastSeq 记录已展示的最大帧序号，用于 SSE 断线重连后的历史回放去重。
let lastSeq = 0
// statusTimer 合并高频收发帧的状态刷新，避免每帧一次 HTTP 请求。
let statusTimer = null

onMounted(async () => {
  await Promise.all([loadPorts(), refreshStatus()])
  connectSSE()
})

onUnmounted(() => {
  if (es) es.close()
  if (statusTimer) clearTimeout(statusTimer)
})

async function loadPorts() {
  loadingPorts.value = true
  try {
    ports.value = await api.get('/api/serial/ports')
    if (!form.addr && ports.value.length) form.addr = ports.value[0].path
  } catch (e) {
    ElMessage.error(e.message)
  } finally {
    loadingPorts.value = false
  }
}

async function refreshStatus() {
  try {
    const st = await api.get('/api/serial/console')
    Object.assign(status, st)
    if (st.open) Object.assign(form, st.config)
  } catch (e) {
    // 状态查询失败不打断页面
  }
}

function connectSSE() {
  es = new EventSource('/api/serial/console/events')
  es.addEventListener('console', (ev) => {
    let f
    try {
      f = JSON.parse(ev.data)
    } catch (_) {
      return
    }
    pushFrame(f)
    if (f.dir === 'info' || f.dir === 'error') {
      refreshStatus()
    } else {
      // 收到收发帧后合并刷新一次状态，让顶部收发字节数实时更新。
      scheduleStatusRefresh()
    }
  })
  es.onerror = () => {} // 交给浏览器自动重连
}

function scheduleStatusRefresh() {
  if (statusTimer) return
  statusTimer = setTimeout(() => {
    statusTimer = null
    refreshStatus()
  }, 300)
}

function pushFrame(f) {
  // 断线重连时服务端会回放历史帧，按序号去重避免日志重复。
  if (f.seq) {
    if (f.seq <= lastSeq) return
    lastSeq = f.seq
  }
  frames.value.push(f)
  if (frames.value.length > 2000) frames.value.splice(0, frames.value.length - 2000)
  if (autoScroll.value) {
    nextTick(() => {
      if (logEl.value) logEl.value.scrollTop = logEl.value.scrollHeight
    })
  }
}

async function openPort() {
  if (!form.addr) {
    ElMessage.warning('请选择或输入串口路径')
    return
  }
  opening.value = true
  try {
    const r = await api.post('/api/serial/console/open', { ...form })
    Object.assign(status, r.status)
    ElMessage.success('串口已打开')
  } catch (e) {
    ElMessage.error(e.message)
    await refreshStatus()
  } finally {
    opening.value = false
  }
}

async function closePort() {
  try {
    const r = await api.post('/api/serial/console/close')
    Object.assign(status, r.status)
    ElMessage.success('串口已关闭')
  } catch (e) {
    ElMessage.error(e.message)
  }
}

async function send() {
  if (!status.open) return
  sending.value = true
  try {
    const r = await api.post('/api/serial/console/write', { ...sendForm })
    if (!r.ok) ElMessage.error(`发送失败：${r.error}`)
  } catch (e) {
    ElMessage.error(e.message)
    await refreshStatus()
  } finally {
    sending.value = false
  }
}

// lcusFrame 生成 LCUS 系列 USB 继电器帧：A0 通道 状态 校验，校验为前三字节之和低 8 位。
function hex2(n) {
  return (n & 0xff).toString(16).padStart(2, '0').toUpperCase()
}

function lcusChecksum(channel, state) {
  return (0xa0 + channel + state) & 0xff
}

function lcusFrame(channel, state) {
  return [0xa0, channel, state, lcusChecksum(channel, state)].map(hex2).join(' ')
}

// crc16Modbus 计算 Modbus CRC（多项式 0xA001，低字节在前）。
function crc16Modbus(bytes) {
  let crc = 0xffff
  for (const b of bytes) {
    crc ^= b
    for (let i = 0; i < 8; i++) {
      crc = crc & 1 ? (crc >> 1) ^ 0xa001 : crc >> 1
    }
  }
  return [crc & 0xff, (crc >> 8) & 0xff]
}

// modbusFrame 生成继电器控制帧：fc=5 按吸合/断开写线圈（action 1/0），fc=1 读 8 个线圈。
function modbusFrame(fc, action) {
  const head = [mbUnit.value, fc, (mbCoil.value >> 8) & 0xff, mbCoil.value & 0xff]
  if (fc === 5) {
    head.push(action ? 0xff : 0x00, 0x00)
  } else {
    head.push(0x00, 0x08)
  }
  return [...head, ...crc16Modbus(head)].map(hex2).join(' ')
}

// joinWifi 组网指令 AT+CWJAP="ssid","password"。
function joinWifi() {
  sendText(`AT+CWJAP="${espSsid.value}","${espPass.value}"`)
}

// sendText 以文本模式发送（自动追加 \r\n），用于 ESP AT 指令。
async function sendText(text) {
  if (!status.open) {
    ElMessage.warning('请先打开串口')
    return
  }
  try {
    const r = await api.post('/api/serial/console/write', { data: text, format: 'text', appendCrlf: true })
    if (!r.ok) ElMessage.error(`发送失败：${r.error}`)
  } catch (e) {
    ElMessage.error(e.message)
  }
}

async function sendPreset(hex) {
  if (!status.open) {
    ElMessage.warning('请先打开串口')
    return
  }
  try {
    const r = await api.post('/api/serial/console/write', { data: hex, format: 'hex' })
    if (!r.ok) ElMessage.error(`发送失败：${r.error}`)
  } catch (e) {
    ElMessage.error(e.message)
  }
}

// sendAll 依次发送 1..8 路 LCUS 帧，通道间留出继电器动作时间。
async function sendAll(state) {
  if (!status.open) {
    ElMessage.warning('请先打开串口')
    return
  }
  for (let ch = 1; ch <= 8; ch++) {
    await sendPreset(lcusFrame(ch, state))
    await new Promise((resolve) => setTimeout(resolve, 80))
  }
}

async function clearLog() {
  frames.value = []
  try {
    await api.post('/api/serial/console/clear')
  } catch (_) {
    // 本地已清空，服务端历史清理失败可忽略
  }
}

function fmtTs(v) {
  if (!v) return ''
  const d = new Date(v)
  const p = (n, w = 2) => String(n).padStart(w, '0')
  return `${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}.${p(d.getMilliseconds(), 3)}`
}
</script>

<style scoped>
.muted {
  color: var(--el-text-color-secondary);
  font-size: 13px;
}
.proto-intro {
  color: var(--el-text-color-regular);
  font-size: 13px;
  line-height: 1.8;
}
.proto-intro code {
  margin: 0 2px;
}
.proto-note {
  margin-top: 2px;
  color: var(--el-text-color-secondary);
  font-size: 12px;
}
.proto-example {
  margin-top: 12px;
  padding: 10px 12px;
  border-radius: 6px;
  background: var(--el-fill-color-light);
  font-size: 13px;
  line-height: 1.9;
}
.proto-example code {
  margin: 0 2px;
}
code {
  padding: 1px 5px;
  border-radius: 4px;
  background: var(--el-fill-color);
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
}
code.frame {
  font-size: 13px;
  font-weight: 600;
}
.serial-log {
  height: 340px;
  overflow: auto;
  padding: 10px 12px;
  border-radius: 6px;
  background: #0f1419;
  color: #d6dde6;
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 12.5px;
  line-height: 1.7;
}
.line {
  white-space: pre-wrap;
  word-break: break-all;
}
.ts {
  margin-right: 8px;
  color: #6b7a8c;
}
.dir {
  display: inline-block;
  width: 2.4em;
  margin-right: 6px;
  font-weight: 600;
}
.dir.rx {
  color: #4ade80;
}
.dir.tx {
  color: #60a5fa;
}
.dir.info {
  color: #fbbf24;
}
.dir.error {
  color: #f87171;
}
.hex {
  margin-right: 10px;
  color: #e5e7eb;
}
.text {
  margin-right: 10px;
  color: #93c5fd;
}
.msg {
  color: #cbd5e1;
}
.empty {
  padding-top: 130px;
  text-align: center;
  color: #6b7a8c;
}
</style>
