<script lang="ts" setup>
/**
 * 主机密钥指纹确认弹窗(TOFU)。
 * 首次连接未知主机: 展示 SHA256 指纹, 由用户对照服务器侧指纹后决定是否信任。
 * 密钥变更(known_hosts 已有该主机但指纹不同)属于中间人攻击高风险场景:
 * 只提示拒绝原因, 不提供「信任」按钮, 只能取消。
 */
import {computed} from 'vue'
import {NButton} from 'naive-ui'
import {AlertTriangle, KeyRound, ShieldAlert} from 'lucide-vue-next'
import ModalFrame from './ModalFrame.vue'

const props = withDefaults(defineProps<{
  show: boolean
  /** 远端主机(host:port 或配置中的主机名)。 */
  host: string
  /** 服务端公钥 SHA256 指纹, 形如 SHA256:xxxx。 */
  fingerprint: string
  /** 密钥算法, 如 ssh-ed25519。 */
  keyType?: string
  /** true: 指纹与已记录的不一致, 仅提示不提供信任。 */
  changed?: boolean
  /** 正在写入 known_hosts。 */
  busy?: boolean
}>(), {
  keyType: '',
  changed: false,
  busy: false
})

const emit = defineEmits<{
  'update:show': [v: boolean]
  trust: []
}>()

const title = computed(() => (props.changed ? '主机密钥已变更, 连接被拒绝' : '确认主机密钥指纹'))
</script>

<template>
  <ModalFrame
    :show="props.show"
    :title="title"
    :width="520"
    @update:show="(v: boolean) => emit('update:show', v)"
  >
    <div class="space-y-3 text-xs leading-5">
      <!-- 风险提示: 未知主机(黄) / 密钥变更(红) -->
      <div
        v-if="props.changed"
        class="flex items-start gap-2 rounded border border-danger/40 bg-danger/10 px-2 py-2 text-danger"
      >
        <ShieldAlert :size="14" class="mt-0.5 shrink-0"/>
        <span>
          该主机已在 <span class="font-mono">known_hosts</span> 中记录过其他密钥。可能是服务器重装/更换密钥,
          也可能存在中间人攻击。本次连接已被拒绝, 且不会自动信任; 请先人工核实服务器指纹并手动清理
          数据目录下的 <span class="font-mono">known_hosts</span> 后重试。
        </span>
      </div>
      <div v-else class="flex items-start gap-2 rounded border border-warn/40 bg-warn/10 px-2 py-2 text-warn">
        <AlertTriangle :size="14" class="mt-0.5 shrink-0"/>
        <span>
          首次连接该主机。请确认下方指纹与服务器实际指纹一致
          (服务器侧可用 <span class="font-mono">ssh-keygen -lf /etc/ssh/ssh_host_*_key.pub</span> 查看),
          确认后该密钥将写入 <span class="font-mono">known_hosts</span>, 后续连接自动校验。
        </span>
      </div>

      <!-- 指纹信息 -->
      <div class="space-y-1.5 rounded border border-line bg-raised px-2 py-2">
        <div class="flex gap-2">
          <span class="w-16 shrink-0 text-text-sub">主机</span>
          <span class="min-w-0 break-all font-mono text-text-main">{{ props.host || '(未知)' }}</span>
        </div>
        <div class="flex gap-2">
          <span class="w-16 shrink-0 text-text-sub">算法</span>
          <span class="min-w-0 break-all font-mono text-text-main">{{ props.keyType || '(未知)' }}</span>
        </div>
        <div class="flex gap-2">
          <span class="flex w-16 shrink-0 items-center gap-1 text-text-sub">
            <KeyRound :size="11"/>SHA256
          </span>
          <span class="min-w-0 break-all font-mono text-text-main select-text">{{ props.fingerprint || '(未知)' }}</span>
        </div>
      </div>

      <div class="text-text-sub">
        <template v-if="props.changed">此处不提供一键信任, 关闭后连接保持失败状态。</template>
        <template v-else>取消不会写入任何记录, 下次连接会再次询问。</template>
      </div>
    </div>

    <template #footer>
      <div class="flex justify-end gap-2">
        <n-button size="small" @click="emit('update:show', false)">取消</n-button>
        <n-button
          v-if="!props.changed"
          size="small"
          type="primary"
          :loading="props.busy"
          :disabled="props.busy || !props.fingerprint"
          @click="emit('trust')"
        >
          信任并连接
        </n-button>
      </div>
    </template>
  </ModalFrame>
</template>
