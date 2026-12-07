import { useEffect, useState } from 'react';
import {
  Alert,
  App as AntApp,
  Badge,
  Button,
  Card,
  Descriptions,
  Form,
  Input,
  Modal,
  Row,
  Col,
  Skeleton,
  Space,
  Switch,
  Table,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import {
  ApiOutlined,
  CloudServerOutlined,
  CodeOutlined,
  CopyOutlined,
  EditOutlined,
  PlusOutlined,
  ReloadOutlined,
  ThunderboltOutlined,
} from '@ant-design/icons';
import { apiRequest } from '../api';
import { formatTime, verifyFailureMeta } from '../constants';

const { Text, Paragraph } = Typography;

function ReachableTag({ agent }) {
  if (agent.reachable === null || agent.reachable === undefined) {
    return <Tag>未检查</Tag>;
  }
  const tag = agent.reachable ? (
    <Badge status="success" text="可达" />
  ) : (
    <Badge status="error" text="不可达" />
  );
  const reason = agent.verification?.hint || agent.last_error;
  return reason ? <Tooltip title={reason}>{tag}</Tooltip> : tag;
}

function JobsCell({ agent }) {
  if (!agent.jobs_known) {
    return (
      <Tooltip title="Agent 当前不可达，无法获取任务数；这不代表任务数为 0。">
        <Text type="secondary">未知</Text>
      </Tooltip>
    );
  }
  return (
    <Space size={12}>
      <span>
        运行 <Text strong>{agent.running_jobs ?? 0}</Text>
      </span>
      <span>
        排队 <Text strong>{agent.queued_jobs ?? 0}</Text>
      </span>
    </Space>
  );
}

function VerificationAlert({ verification, enabled, onEnable, enabling }) {
  if (!verification) {
    return (
      <Alert
        type="info"
        showIcon
        message="尚未验证连接"
        description="完成安装后点击「测试连接」。业务后端会请求 /api/v1/info 并核对 AGENT_ID。"
      />
    );
  }
  if (!verification.ok) {
    const meta = verifyFailureMeta(verification.code);
    return (
      <Alert
        type="error"
        showIcon
        message={`连接验证失败：${meta.label}${verification.code ? `（${verification.code}）` : ''}`}
        description={
          <Space direction="vertical" size={4}>
            <span>{verification.message}</span>
            <span>{verification.hint || meta.description}</span>
          </Space>
        }
      />
    );
  }
  if (!enabled) {
    return (
      <Alert
        type="warning"
        showIcon
        message="连接验证通过，但 Agent 仍为停用状态"
        description={
          <Space direction="vertical" size={8}>
            <span>
              已确认 Agent {verification.expected_agent_id || ''}（版本 {verification.agent_version || '—'}
              ，运行 {verification.running_jobs ?? 0}，排队 {verification.queued_jobs ?? 0}）。停用期间不会接收新任务。
            </span>
            <Button type="primary" size="small" loading={enabling} onClick={onEnable}>
              手动启用 Agent
            </Button>
          </Space>
        }
      />
    );
  }
  return (
    <Alert
      type="success"
      showIcon
      message="连接验证通过，Agent 已启用"
      description={`Agent ${verification.expected_agent_id || ''}，版本 ${verification.agent_version || '—'}，运行 ${
        verification.running_jobs ?? 0
      }，排队 ${verification.queued_jobs ?? 0}。可以首次建单。`}
    />
  );
}

async function copyText(text) {
  if (navigator.clipboard?.writeText) {
    await navigator.clipboard.writeText(text);
    return;
  }
  const textarea = document.createElement('textarea');
  textarea.value = text;
  textarea.style.position = 'fixed';
  textarea.style.opacity = '0';
  document.body.appendChild(textarea);
  textarea.focus();
  textarea.select();
  const ok = document.execCommand('copy');
  document.body.removeChild(textarea);
  if (!ok) throw new Error('浏览器不支持自动复制，请手动选择命令复制');
}

export default function AgentManagement({ user }) {
  const { message, modal } = AntApp.useApp();
  const [form] = Form.useForm();
  const [agents, setAgents] = useState([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState(null);
  const [modalOpen, setModalOpen] = useState(false);
  const [editing, setEditing] = useState(null);
  const [saving, setSaving] = useState(false);
  const [testingId, setTestingId] = useState(null);
  const [togglingId, setTogglingId] = useState(null);

  const [installOpen, setInstallOpen] = useState(false);
  const [installAgent, setInstallAgent] = useState(null);
  const [installData, setInstallData] = useState(null);
  const [installError, setInstallError] = useState(null);
  const [installLoading, setInstallLoading] = useState(false);
  const [installTesting, setInstallTesting] = useState(false);
  const [installEnabling, setInstallEnabling] = useState(false);
  const [verification, setVerification] = useState(null);

  const loadAgents = async (silent = false) => {
    if (!silent) setLoading(true);
    try {
      const data = await apiRequest('/api/v1/admin/agents', { user });
      setAgents(data?.items || []);
      setError(null);
    } catch (requestError) {
      setError(requestError);
      if (!silent) message.error(`加载 Agent 失败：${requestError.message}`);
    } finally {
      if (!silent) setLoading(false);
    }
  };

  useEffect(() => {
    loadAgents();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [user]);

  const openCreate = () => {
    setEditing(null);
    form.resetFields();
    form.setFieldsValue({ enabled: true });
    setModalOpen(true);
  };

  const openEdit = (agent) => {
    setEditing(agent);
    form.resetFields();
    form.setFieldsValue({
      agent_id: agent.agent_id,
      display_name: agent.display_name,
      region: agent.region,
      api_url: agent.api_url,
      token: '',
      enabled: agent.enabled,
    });
    setModalOpen(true);
  };

  const openInstall = async (agent, initialVerification) => {
    const merged = { ...agent, verification: initialVerification || agent.verification || null };
    setInstallAgent(merged);
    setVerification(merged.verification);
    setInstallOpen(true);
    setInstallData(null);
    setInstallError(null);
    setInstallLoading(true);
    try {
      const data = await apiRequest(`/api/v1/admin/agents/${agent.id}/install`, { user });
      setInstallData(data);
    } catch (requestError) {
      setInstallError(requestError);
    } finally {
      setInstallLoading(false);
    }
  };

  const handleSave = async () => {
    const values = await form.validateFields();
    setSaving(true);
    try {
      if (editing) {
        const body = {
          display_name: values.display_name,
          region: values.region,
          api_url: values.api_url,
          enabled: values.enabled,
        };
        if (values.token && values.token.trim()) body.token = values.token.trim();
        await apiRequest(`/api/v1/admin/agents/${editing.id}`, {
          user,
          method: 'PUT',
          body,
        });
        message.success('Agent 已更新');
        setModalOpen(false);
        loadAgents(true);
      } else {
        const created = await apiRequest('/api/v1/admin/agents', {
          user,
          method: 'POST',
          body: {
            agent_id: values.agent_id,
            display_name: values.display_name,
            region: values.region,
            api_url: values.api_url,
            token: values.token,
            enabled: values.enabled,
          },
        });
        const verified = created?.verification?.ok;
        message.success(
          verified
            ? 'Agent 已添加，/info 与 AGENT_ID 验证通过'
            : 'Agent 已添加，但暂未启用：请按安装命令完成部署',
        );
        setModalOpen(false);
        await loadAgents(true);
        // 新增成功后立即给出可复制的一键安装命令；已有 Agent 也可从行内「安装」进入。
        openInstall(created, created?.verification || null);
      }
    } catch (requestError) {
      message.error(requestError.message);
    } finally {
      setSaving(false);
    }
  };

  const runTest = async (agent) => {
    const result = await apiRequest(`/api/v1/admin/agents/${agent.id}/test`, {
      user,
      method: 'POST',
    });
    const nextVerification = result.verification || result.agent?.verification || null;
    return { result, verification: nextVerification };
  };

  const handleTest = async (agent) => {
    setTestingId(agent.id);
    try {
      const { result, verification: nextVerification } = await runTest(agent);
      if (result.ok) {
        message.success(
          `连接成功：Agent ${result.agent?.agent_id || agent.agent_id}，版本 ${
            nextVerification?.agent_version || '—'
          }，运行 ${nextVerification?.running_jobs ?? 0}，排队 ${nextVerification?.queued_jobs ?? 0}`,
        );
        if (!result.agent?.enabled) {
          modal.confirm({
            title: '连接验证通过，但 Agent 仍为停用',
            content: '停用期间不会接收新任务。现在手动启用这台 Agent 吗？',
            okText: '手动启用',
            cancelText: '先不启用',
            onOk: () => applyEnabled(result.agent || agent, true),
          });
        }
      } else {
        const meta = verifyFailureMeta(nextVerification?.code);
        modal.error({
          title: `连接验证失败：${meta.label}`,
          width: 620,
          content: (
            <Space direction="vertical" size={6}>
              <span>{nextVerification?.message || result.message}</span>
              <Text type="secondary">{nextVerification?.hint || meta.description}</Text>
              <Text type="secondary">
                若尚未安装，请先使用该 Agent 的「安装」命令完成部署；修复后再次点击「测试连接」。
              </Text>
            </Space>
          ),
        });
      }
      await loadAgents(true);
    } catch (requestError) {
      message.error(`测试连接失败：${requestError.message}`);
    } finally {
      setTestingId(null);
    }
  };

  const handleTestFromInstall = async () => {
    if (!installAgent) return;
    setInstallTesting(true);
    try {
      const { result, verification: nextVerification } = await runTest(installAgent);
      setVerification(nextVerification);
      setInstallAgent((prev) => ({
        ...prev,
        ...(result.agent || {}),
        verification: nextVerification,
      }));
      await loadAgents(true);
      if (result.ok) {
        message.success('连接验证通过');
      } else {
        message.error(`连接验证失败：${verifyFailureMeta(nextVerification?.code).label}`);
      }
    } catch (requestError) {
      message.error(`测试连接失败：${requestError.message}`);
    } finally {
      setInstallTesting(false);
    }
  };

  const applyEnabled = async (agent, enabled) => {
    setTogglingId(agent.id);
    if (installOpen && installAgent?.id === agent.id) setInstallEnabling(true);
    try {
      await apiRequest(`/api/v1/admin/agents/${agent.id}/enabled`, {
        user,
        method: 'POST',
        body: { enabled },
      });
      message.success(enabled ? 'Agent 已启用，可以首次建单' : 'Agent 已停用，新任务将被拒绝');
      setInstallAgent((prev) => (prev && prev.id === agent.id ? { ...prev, enabled } : prev));
      setVerification((prev) =>
        prev && prev.ok ? { ...prev, hint: enabled ? 'Agent 已启用，可以首次建单。' : prev.hint } : prev,
      );
      await loadAgents(true);
    } catch (requestError) {
      message.error(requestError.message);
    } finally {
      setTogglingId(null);
      setInstallEnabling(false);
    }
  };

  const handleToggle = (agent) => {
    if (agent.enabled) {
      modal.confirm({
        title: `停用 ${agent.display_name}？`,
        content:
          '停用后业务后端会拒绝向这台 Agent 提交新任务；已接收的任务继续运行并可查询，Agent 进程不会停止。',
        okText: '停用',
        okButtonProps: { danger: true },
        cancelText: '取消',
        onOk: () => applyEnabled(agent, false),
      });
    } else {
      applyEnabled(agent, true);
    }
  };

  const handleCopyCommand = async () => {
    if (!installData?.command) return;
    try {
      await copyText(installData.command);
      message.success('安装命令已复制；Token 不在命令中');
    } catch (copyError) {
      message.error(copyError.message);
    }
  };

  const columns = [
    {
      title: 'Agent',
      key: 'agent',
      width: 220,
      render: (_, agent) => (
        <Space direction="vertical" size={0}>
          <Space size={6} wrap>
            <Text strong>{agent.display_name}</Text>
            {agent.enabled ? (
              <Tag color="green" bordered={false}>
                已启用
              </Tag>
            ) : (
              <Tag color="default" bordered={false}>
                已停用
              </Tag>
            )}
          </Space>
          <Text type="secondary" style={{ fontSize: 12 }} className="job-id">
            {agent.agent_id}
          </Text>
        </Space>
      ),
    },
    {
      title: '地区',
      dataIndex: 'region',
      width: 90,
    },
    {
      title: 'API 地址',
      dataIndex: 'api_url',
      width: 210,
      render: (value) => (
        <Text copyable={{ text: value }} className="job-id" style={{ fontSize: 12, wordBreak: 'break-all' }}>
          {value}
        </Text>
      ),
    },
    {
      title: '启用',
      dataIndex: 'enabled',
      width: 80,
      render: (value, agent) => (
        <Switch
          size="small"
          checked={value}
          loading={togglingId === agent.id}
          onChange={() => handleToggle(agent)}
        />
      ),
    },
    {
      title: '当前可达',
      key: 'reachable',
      width: 95,
      render: (_, agent) => <ReachableTag agent={agent} />,
    },
    {
      title: '运行 / 排队',
      key: 'jobs',
      width: 150,
      render: (_, agent) => <JobsCell agent={agent} />,
    },
    {
      title: '最近检查',
      key: 'lastCheck',
      width: 160,
      render: (_, agent) => (
        <Space direction="vertical" size={0}>
          <Text style={{ fontSize: 12 }}>{formatTime(agent.last_check_at)}</Text>
          {agent.last_check_ok !== null && agent.last_check_ok !== undefined && (
            <Tooltip title={agent.verification?.hint || agent.last_error || ''}>
              <Tag
                bordered={false}
                color={agent.last_check_ok ? 'success' : 'error'}
                style={{ marginInlineEnd: 0 }}
              >
                {agent.last_check_ok
                  ? '检查成功'
                  : `检查失败：${verifyFailureMeta(agent.verification?.code).label}`}
              </Tag>
            </Tooltip>
          )}
        </Space>
      ),
    },
    {
      title: '最近成功联系',
      dataIndex: 'last_ok_at',
      width: 170,
      render: (value) => <Text style={{ fontSize: 12 }}>{formatTime(value)}</Text>,
    },
    {
      title: '操作',
      key: 'actions',
      width: 260,
      fixed: 'right',
      render: (_, agent) => (
        <Space size={0}>
          <Button
            type="link"
            size="small"
            icon={<ThunderboltOutlined />}
            loading={testingId === agent.id}
            onClick={() => handleTest(agent)}
          >
            测试
          </Button>
          <Button type="link" size="small" icon={<CodeOutlined />} onClick={() => openInstall(agent)}>
            安装
          </Button>
          <Button type="link" size="small" icon={<EditOutlined />} onClick={() => openEdit(agent)}>
            编辑
          </Button>
        </Space>
      ),
    },
  ];

  return (
    <Card
      title={
        <Space>
          <CloudServerOutlined />
          <span>Agent 管理</span>
          <Tag bordered={false}>{agents.length}</Tag>
        </Space>
      }
      extra={
        <Space>
          <Button icon={<ReloadOutlined />} onClick={() => loadAgents()} loading={loading}>
            刷新状态
          </Button>
          <Button type="primary" icon={<PlusOutlined />} onClick={openCreate}>
            新增 Agent
          </Button>
        </Space>
      }
      className="panel-card"
    >
      <Alert
        type="info"
        showIcon
        style={{ marginBottom: 16 }}
        message="新增后立即验证 /info 与 AGENT_ID"
        description="验证失败的新 Agent 会自动保持停用，并给出可复制的 Linux systemd 安装命令。完成安装、测试连接通过后，再手动启用并首次建单。停用只影响新任务，不停止 Agent 进程。"
      />
      {error && (
        <Alert
          type="error"
          showIcon
          style={{ marginBottom: 16 }}
          message="加载 Agent 列表失败"
          description={error.message}
          action={
            <Button size="small" onClick={() => loadAgents()}>
              重试
            </Button>
          }
        />
      )}
      <Table
        rowKey="id"
        size="middle"
        loading={loading}
        columns={columns}
        dataSource={agents}
        scroll={{ x: 1450 }}
        pagination={false}
        locale={{ emptyText: '还没有 Agent，点击「新增 Agent」添加' }}
      />

      <Modal
        title={editing ? `编辑 Agent：${editing.display_name}` : '新增 Agent'}
        open={modalOpen}
        onCancel={() => setModalOpen(false)}
        onOk={handleSave}
        confirmLoading={saving}
        okText={editing ? '保存' : '添加并验证'}
        destroyOnHidden
        forceRender
        width={560}
      >
        <Form form={form} layout="vertical" requiredMark={false} style={{ marginTop: 16 }}>
          <Form.Item
            name="agent_id"
            label="Agent 稳定标识"
            rules={[
              { required: true, message: '请输入 Agent 标识' },
              {
                pattern: /^[A-Za-z0-9._-]{1,64}$/,
                message: '只能包含字母、数字、点、下划线、短横线，长度 1-64',
              },
            ]}
            extra={editing ? '稳定标识创建后不可修改。' : '对应 Agent 启动配置中的 AGENT_ID，如 hk-2。'}
          >
            <Input disabled={!!editing} placeholder="例如 hk-2" />
          </Form.Item>
          <Row gutter={16}>
            <Col span={12}>
              <Form.Item
                name="display_name"
                label="显示名"
                rules={[{ required: true, message: '请输入显示名' }]}
              >
                <Input placeholder="例如 香港2" />
              </Form.Item>
            </Col>
            <Col span={12}>
              <Form.Item
                name="region"
                label="地区"
                rules={[{ required: true, message: '请输入地区' }]}
              >
                <Input placeholder="例如 香港" />
              </Form.Item>
            </Col>
          </Row>
          <Form.Item
            name="api_url"
            label="API 地址"
            rules={[
              { required: true, message: '请输入 Agent API 地址' },
              { type: 'url', message: '请输入合法的 http(s) URL' },
            ]}
            extra="业务后端访问 Agent 的地址，例如 http://127.0.0.1:8788。新增后会立即请求 /api/v1/info 并核对 AGENT_ID。"
          >
            <Input prefix={<ApiOutlined />} placeholder="http://127.0.0.1:8788" />
          </Form.Item>
          <Form.Item
            name="token"
            label="访问凭据"
            rules={editing ? [] : [{ required: true, message: '请输入访问凭据' }]}
            extra={
              editing
                ? '留空表示不修改现有凭据。'
                : '仅业务后端持有；安装脚本会在目标终端隐藏输入，不会把 Token 写进安装命令。'
            }
          >
            <Input.Password placeholder={editing ? '留空则不修改' : 'Agent 的 Bearer Token'} />
          </Form.Item>
          <Form.Item
            name="enabled"
            label="启用"
            valuePropName="checked"
            extra="若新增后验证失败，会自动保持停用，避免用户选中尚未安装的服务器。"
          >
            <Switch checkedChildren="启用" unCheckedChildren="停用" />
          </Form.Item>
        </Form>
      </Modal>

      <Modal
        title={installAgent ? `安装 / 验证：${installAgent.display_name || installAgent.agent_id}` : '安装 Agent'}
        open={installOpen}
        onCancel={() => setInstallOpen(false)}
        width={760}
        destroyOnHidden
        footer={[
          <Button key="close" onClick={() => setInstallOpen(false)}>
            关闭
          </Button>,
          <Button
            key="test"
            type="primary"
            icon={<ThunderboltOutlined />}
            loading={installTesting}
            onClick={handleTestFromInstall}
          >
            测试连接
          </Button>,
        ]}
      >
        <Space direction="vertical" size={16} style={{ width: '100%' }}>
          <VerificationAlert
            verification={verification}
            enabled={!!installAgent?.enabled}
            enabling={installEnabling}
            onEnable={() => applyEnabled(installAgent, true)}
          />

          {installError && (
            <Alert
              type="error"
              showIcon
              message="无法生成安装命令"
              description={
                <Space direction="vertical" size={2}>
                  <span>{installError.message}</span>
                  <Text type="secondary">
                    本地演示请先执行 make release；生产请给 nodecheck-bizdemo 配置
                    -install-base-url（固定版本 Release 下载目录）或 -release-dir。
                  </Text>
                </Space>
              }
            />
          )}

          {installLoading && <Skeleton active paragraph={{ rows: 5 }} />}

          {!installLoading && installData && (
            <>
              <Descriptions
                size="small"
                column={2}
                items={[
                  { key: 'agent', label: 'Agent ID', children: installData.agent_id },
                  { key: 'version', label: '固定版本', children: `v${installData.version}` },
                  { key: 'listen', label: '监听地址', children: installData.listen || '—' },
                  {
                    key: 'script',
                    label: '安装脚本',
                    children: <Text copyable={{ text: installData.script_url }}>{installData.script_url}</Text>,
                  },
                ]}
              />

              <div>
                <Space style={{ marginBottom: 8 }} wrap>
                  <Text strong>一键安装命令</Text>
                  <Tag color="blue" bordered={false}>
                    不含 Token
                  </Tag>
                </Space>
                <Input.TextArea
                  value={installData.command}
                  readOnly
                  autoSize={{ minRows: 4, maxRows: 8 }}
                  className="install-command"
                  style={{
                    fontFamily: 'ui-monospace, SFMono-Regular, Menlo, Consolas, monospace',
                    fontSize: 12,
                  }}
                />
                <Space style={{ marginTop: 8 }} wrap>
                  <Button type="primary" ghost icon={<CopyOutlined />} onClick={handleCopyCommand}>
                    复制命令
                  </Button>
                  <Text type="secondary" style={{ fontSize: 12 }}>
                    在目标 Linux（amd64 / arm64）终端执行
                  </Text>
                </Space>
              </div>

              <Alert
                type="info"
                showIcon
                message="Token 只在目标终端隐藏输入"
                description={installData.token_note}
              />

              <div>
                <Text strong>执行后</Text>
                <ol style={{ margin: '8px 0 0', paddingLeft: 20 }}>
                  {installData.steps?.map((step) => (
                    <li key={step}>{step}</li>
                  ))}
                </ol>
              </div>

              <Paragraph type="secondary" style={{ fontSize: 12, marginBottom: 0 }}>
                {installData.assets_hint}
                脚本会校验 SHA256、安装 systemd 服务并回读 /info；下载/版本/启动校验失败时保留旧服务。重装会保留
                AGENT_ID、Token 和 SQLite 数据库。
              </Paragraph>
            </>
          )}
        </Space>
      </Modal>
    </Card>
  );
}
