import dayjs from 'dayjs';

export const DEMO_USERS = [
  { value: 'u_alice', label: 'Alice', description: '普通用户', role: 'user' },
  { value: 'u_bob', label: 'Bob', description: '普通用户', role: 'user' },
  { value: 'admin', label: '管理员', description: '全部权限', role: 'admin' },
];

export const MODE_LABELS = {
  tcp: 'TCP',
  proxy: '代理',
  both: 'TCP + 代理',
};

export const JOB_STATUS = {
  queued: { color: 'default', label: '排队中' },
  running: { color: 'processing', label: '检测中' },
  completed: { color: 'success', label: '已完成' },
  interrupted: { color: 'warning', label: '已中断' },
};

export const ERROR_LABELS = {
  invalid_link: '链接格式错误',
  unsupported_protocol: '协议不支持',
  tcp_failed: 'TCP 连接失败',
  proxy_failed: '代理请求失败',
  timeout: '检测超时',
  interrupted: '任务中断',
  internal_error: '内部错误',
};

// 检测失败的提示：区分“TCP 入口”和“代理链路”，避免只显示一个笼统的“超时/失败”。
export const CHECK_FAILURES = {
  tcp: {
    timeout: {
      label: '入口超时',
      title: 'TCP 连接失败：入口超时',
      description:
        '在限定时间内未完成与节点入口的 TCP 握手。常见原因：入口端口未开放、被防火墙/安全组拦截、域名解析异常或线路中断。',
    },
    tcp_failed: {
      label: 'TCP 连接失败',
      title: 'TCP 连接失败',
      description:
        '无法与节点入口建立 TCP 连接。常见原因：端口拒绝、域名解析失败、网络不可达，或节点入口已下线。',
    },
    default: {
      label: 'TCP 异常',
      title: 'TCP 检测异常',
      description: 'TCP 检测未能完成，请结合技术信息排查入口地址、端口和网络。',
    },
  },
  proxy: {
    timeout: {
      label: '代理超时',
      title: '代理请求失败：代理超时',
      description:
        '节点入口 TCP 可连接，但代理握手或访问测试网址超过时限。常见原因：Reality/TLS 握手超时、节点出口拥塞、线路抖动，或目标网址不可达。',
    },
    proxy_failed: {
      label: '代理故障',
      title: '代理请求失败：代理故障',
      description:
        '节点入口可连接，但代理请求失败。常见原因：UUID/密码/协议参数错误、Reality 公钥或 SNI 不匹配、节点认证或出口故障，或测试网址返回异常。',
    },
    default: {
      label: '代理异常',
      title: '代理检测异常',
      description: '代理检测未能完成，请结合技术信息排查节点配置和出口链路。',
    },
  },
};

export function checkFailureMeta(detail, isProxy = false) {
  const group = CHECK_FAILURES[isProxy ? 'proxy' : 'tcp'];
  return group[detail?.error_code] || group.default;
}

export function resultFailureMeta(record) {
  if (!record) {
    return { label: '失败', title: '检测失败', description: '检测未能完成。' };
  }
  if (record.tcp && record.tcp.ok === false) return checkFailureMeta(record.tcp, false);
  if (record.proxy && record.proxy.ok === false) return checkFailureMeta(record.proxy, true);
  const label = ERROR_LABELS[record.error_code] || '失败';
  return {
    label,
    title: label,
    description: record.error || '检测未能完成，请查看技术信息后重试。',
  };
}

// Agent 连接验证失败分类；与后端 internal/bizdemo/client.go 的 code 对应。
export const VERIFY_FAILURES = {
  unreachable: {
    label: '无法连接',
    description:
      '目标机还没有可访问的 Agent。常见原因：尚未安装/启动、端口未监听、安全组或防火墙未放行、API 地址写错。',
  },
  timeout: {
    label: '连接超时',
    description: '在限定时间内未收到 Agent 响应。请检查网络、安全组、反向代理超时和 Agent 启动日志。',
  },
  dns_failure: {
    label: '域名解析失败',
    description: '业务后端无法解析 API 地址域名，请检查 DNS 或改用可达的 IP/内网域名。',
  },
  tls_error: {
    label: 'TLS 校验失败',
    description: 'HTTPS 证书域名、有效期或信任链不匹配；请检查反向代理证书。',
  },
  unauthorized: {
    label: 'Token 不匹配',
    description: '目标 Agent 拒绝了这个 Token。请确认页面填写的凭据与目标机 agent.env 中的 AGENT_TOKEN 完全一致。',
  },
  endpoint_not_found: {
    label: '不是 Agent API',
    description: 'API 地址没有 /api/v1/info，可能指向了网页、旧版本或错误的反向代理路径。',
  },
  agent_id_mismatch: {
    label: 'Agent 标识不匹配',
    description: '目标机运行的 AGENT_ID 与页面填写的不一致。请改成目标实际标识，或在目标机用该标识重装。',
  },
  invalid_response: {
    label: '响应格式异常',
    description: '目标返回的不是合法的 Agent /info 响应，请确认地址和版本。',
  },
  agent_error: {
    label: 'Agent 内部错误',
    description: 'Agent 返回 5xx，请查看目标机 journalctl -u nodecheck-agent。',
  },
  http_error: {
    label: 'HTTP 状态异常',
    description: 'Agent 返回了非预期 HTTP 状态，请检查反向代理和 API 地址。',
  },
};

export function verifyFailureMeta(code) {
  return (
    VERIFY_FAILURES[code] || {
      label: '验证失败',
      description: '请检查 Agent 安装、API 地址、Token 和 AGENT_ID。',
    }
  );
}

export const STATUS_OPTIONS = [
  { value: 'queued', label: '排队中' },
  { value: 'running', label: '检测中' },
  { value: 'completed', label: '已完成' },
  { value: 'interrupted', label: '已中断' },
];

export const DEMO_NODE_LINK = 'socks5://demo:s3cret@127.0.0.1:19080#Local-Demo';

export function formatTime(value) {
  if (!value) return '—';
  return dayjs(value).format('YYYY-MM-DD HH:mm:ss');
}

export function shortId(value) {
  if (!value) return '';
  return value.replace(/^(bj_|job_)/, '').slice(0, 8);
}

export function jobTitle(job) {
  if (!job) return '';
  return `${job.agent_name || job.agent_id || '检测任务'} · ${MODE_LABELS[job.mode] || job.mode || ''}`;
}
