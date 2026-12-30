<script setup lang="ts">
import SaveBar from '../settings/SaveBar.vue'
import {
  centerHost,
  centerMeta,
  centerPublicURL,
  centerSaving,
  centerSettingsDirty,
  centerTenantURL,
  loadConfigCenter,
  saveCenterSettings,
} from '../settings/configCenterState'
import { toast } from '../../stores/toast'

async function save() {
  const err = await saveCenterSettings()
  if (err) {
    toast(err, 'error')
    return
  }
  await loadConfigCenter(false)
}
</script>

<template>
  <div class="stack" style="gap: 16px">
    <div class="card">
      <div class="card-header">
        <div>
          <div class="card-title">配置中心设置</div>
          <div class="card-sub">本机是否充当企业配置中心，以及给纳管节点下发的配置中心地址</div>
        </div>
        <div v-if="centerMeta" class="small muted-2">
          {{ centerMeta.host_config_center ? '本机已开启配置中心' : '本机未开启配置中心' }}
          · 当前发布版本：{{ centerMeta.current_version ? '#' + centerMeta.current_version : '未发布' }}
        </div>
      </div>
      <div class="form-grid">
        <div class="field">
          <label class="row small" style="height: 38px">
            <input v-model="centerHost" class="checkbox" type="checkbox" />
            本机充当企业配置中心（全局只应有一台开启）
          </label>
        </div>
        <div class="field">
          <label>配置中心对外地址</label>
          <input v-model="centerPublicURL" class="input mono" placeholder="例如 https://fleet.example.com:30000" />
        </div>
        <div class="field">
          <label>给纳管节点下发的配置中心地址</label>
          <input v-model="centerTenantURL" class="input mono" placeholder="留空则用上面的对外地址（仅本机开启配置中心时）" />
        </div>
      </div>
      <div class="small muted-2" style="margin-top: 10px">
        对外地址不能填 127.0.0.1：员工浏览器登录和节点拉配置都要能访问到。改地址后，已纳管节点会自动重写启动参数并重启。
      </div>
    </div>

    <SaveBar :dirty="centerSettingsDirty" :saving="centerSaving" label="这一页" @save="save" />
  </div>
</template>
