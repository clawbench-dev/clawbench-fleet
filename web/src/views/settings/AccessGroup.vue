<script setup lang="ts">
import { computed, ref } from 'vue'
import { LoaderCircle } from 'lucide-vue-next'
import JobDialog from './JobDialog.vue'
import SaveBar from './SaveBar.vue'
import { cert, form, groupDirty, jobs, jobRunning, meta, regenerateCert, saveGroup, savingGroups } from './state'
import { toast } from '../../stores/toast'

const dirty = computed(() => groupDirty('access'))
const busy = computed(() => savingGroups.value.includes('access'))
const certSaving = ref(false)
const applyRunning = computed(() => jobRunning(jobs.config))
const dialogOpen = ref(false)
const guestURL = computed(() => window.location.origin + '/guest')

const sshReady = computed(
  () => !!meta.value?.ssh_status.installed && !!meta.value?.ssh_status.running && !!meta.value?.ssh_status.password_auth,
)

async function save() {
  const err = await saveGroup('access')
  if (err) toast(err, 'error')
}

async function onRegenerateCert() {
  certSaving.value = true
  const err = await regenerateCert()
  certSaving.value = false
  if (err) toast(err, 'error')
}

function openApply() {
  dialogOpen.value = true
}
</script>

<template>
  <div class="stack" style="gap: 16px">
    <div class="card">
      <div class="card-header">
        <div>
          <div class="card-title">对外访问</div>
          <div class="card-sub">员工拿到的地址会显示成这个主机名或 IP</div>
        </div>
      </div>
      <div class="form-grid">
        <div class="field">
          <label>对外主机名 / IP</label>
          <input v-model="form.public_host" class="input mono" placeholder="留空则跟随浏览器的访问地址" />
        </div>
        <div class="field">
          <label>租户端口转发</label>
          <label class="row small" style="height: 38px">
            <input v-model="form.allow_port_forward" class="checkbox" type="checkbox" />
            允许员工在自己的实例里开端口转发
          </label>
        </div>
      </div>
      <div class="small muted-2" style="margin-top: 10px">
        员工地址固定用 https。这里留空时，地址里的 IP 就用你现在浏览器访问平台所用的那个地址。
      </div>
    </div>

    <div class="card">
      <div class="card-header">
        <div>
          <div class="card-title">HTTPS 证书</div>
          <div class="card-sub">平台统一生成一份自签证书，下发给所有实例共用</div>
        </div>
        <div class="row">
          <label class="row small">
            <input v-model="form.tls_enabled" class="checkbox" type="checkbox" />
            给所有实例启用 HTTPS
          </label>
          <button class="btn btn-sm" type="button" :disabled="certSaving" @click="onRegenerateCert">
            <LoaderCircle v-if="certSaving" :size="14" class="spin" />
            {{ certSaving ? '正在生成…' : '重新生成证书' }}
          </button>
        </div>
      </div>
      <div class="form-grid">
        <div class="field">
          <label>证书目录（留空用数据目录下的 certs）</label>
          <input v-model="form.tls_cert_dir" class="input mono" placeholder="留空则自动使用 &lt;数据目录&gt;/certs" />
        </div>
      </div>
      <div v-if="cert" class="detail-grid" style="margin-top: 12px">
        <div class="detail-item">
          <span class="detail-label">状态</span>
          <span class="detail-value">{{ cert.exists ? (cert.self_signed ? '自签证书，已就绪' : '证书已就绪') : '尚未生成' }}</span>
        </div>
        <div class="detail-item">
          <span class="detail-label">目录</span>
          <span class="detail-value mono small">{{ cert.dir }}</span>
        </div>
        <div class="detail-item">
          <span class="detail-label">有效期至</span>
          <span class="detail-value">{{ cert.not_after || '—' }}</span>
        </div>
        <div class="detail-item">
          <span class="detail-label">覆盖地址</span>
          <span class="detail-value mono small">{{ [...(cert.dns_names || []), ...(cert.ips || [])].join(', ') || '—' }}</span>
        </div>
      </div>
      <div class="small muted-2" style="margin-top: 10px">
        这是自签证书，员工第一次打开实例时浏览器会警告一次，点继续即可。换掉它或改完证书设置后，要下发一次才会生效。
      </div>
    </div>

    <div class="card">
      <div class="card-header">
        <div>
          <div class="card-title">SSH 登录</div>
          <div class="card-sub">平台只准备租户账号，不会修改服务器的 sshd 配置</div>
        </div>
        <span class="badge" :class="sshReady ? 'badge-ok' : 'badge-failed'">
          {{ sshReady ? '可用' : '需要处理' }}
        </span>
      </div>
      <label class="row small">
        <input v-model="form.ssh_enabled" class="checkbox" type="checkbox" />
        新建租户默认开启 SSH（每个租户还能单独关掉）
      </label>
      <div v-if="meta" class="detail-grid" style="margin-top: 12px">
        <div class="detail-item">
          <span class="detail-label">sshd</span>
          <span class="detail-value">{{ meta.ssh_status.installed ? (meta.ssh_status.running ? '已安装，运行中' : '已安装，未运行') : '未安装' }}</span>
        </div>
        <div class="detail-item">
          <span class="detail-label">端口</span>
          <span class="detail-value mono">{{ meta.ssh_status.port || 22 }}</span>
        </div>
        <div class="detail-item">
          <span class="detail-label">密码登录</span>
          <span class="detail-value">{{ meta.ssh_status.password_auth ? '已允许' : '未允许' }}</span>
        </div>
      </div>
      <div v-if="meta?.ssh_status.problem" class="row small" style="color: var(--amber); margin-top: 10px">
        {{ meta.ssh_status.problem }}
      </div>
      <div class="small muted-2" style="margin-top: 10px">
        员工用和网页登录相同的密码 SSH。要关闭密码登录的全局策略、或只允许密钥登录，请直接改服务器的
        sshd 配置，平台不会覆盖它。
      </div>
    </div>

    <div class="card">
      <div class="card-header">
        <div>
          <div class="card-title">员工自助页</div>
          <div class="card-sub">免登录的只读页面，员工在上面查自己的实例地址和端口</div>
        </div>
        <a class="btn btn-sm" :href="`/guest`" target="_blank" rel="noopener">打开看看</a>
      </div>
      <div class="stack">
        <label class="row small">
          <input v-model="form.guest_enabled" class="checkbox" type="checkbox" />
          开启员工自助页（任何能访问本机的人都能看到实例名和端口，不需要登录）
        </label>
        <div class="field">
          <label>公告（显示在页面顶部，可留空）</label>
          <textarea
            v-model="form.guest_notice"
            class="textarea"
            maxlength="500"
            placeholder="例如：本周六 9:00-12:00 例行维护，期间实例可能短暂中断"
          />
        </div>
        <div class="field">
          <label>使用说明（显示在页面底部，可留空则用默认文案）</label>
          <textarea
            v-model="form.guest_help"
            class="textarea"
            maxlength="2000"
            placeholder="告诉员工怎么用、找谁帮忙"
          />
        </div>
        <div class="small muted-2">
          页面地址：<a class="mono" :href="guestURL" target="_blank" rel="noopener">{{ guestURL }}</a>
        </div>
      </div>
    </div>

    <div class="row-between" style="gap: 12px">
      <div class="small muted-2">
        对外主机名和员工自助页保存即生效；HTTPS 证书和租户端口转发要写进实例配置，保存后还要点「下发到所有实例」；
        SSH 开关只影响以后新建的租户。
      </div>
      <button class="btn btn-sm" type="button" :disabled="busy" @click="openApply">
        <LoaderCircle v-if="applyRunning" :size="14" class="spin" />
        {{ applyRunning ? `下发中 ${jobs.config?.done}/${jobs.config?.total}` : '下发到所有实例' }}
      </button>
    </div>

    <SaveBar :dirty="dirty" :saving="busy" @save="save" />

    <JobDialog :open="dialogOpen" kind="config" group="access" @close="dialogOpen = false">
      <template #bullets>
        <ul class="small muted" style="margin: 0; padding-left: 18px; line-height: 1.9">
          <li>这一组的设置会先保存，再写进每个实例的配置文件（回收站里的除外）。</li>
          <li>运行中的实例会重启一次，短暂中断几秒。</li>
          <li>已停止或启动失败的实例只改配置文件，下次启动生效。</li>
          <li>正在创建或删除的实例会被跳过。</li>
        </ul>
      </template>
    </JobDialog>
  </div>
</template>

<style scoped>
.spin {
  animation: spin 0.9s linear infinite;
}

@keyframes spin {
  to {
    transform: rotate(360deg);
  }
}
</style>
