import { useEffect, useState } from 'react';
import {
  Alert,
  App as AntApp,
  Button,
  Card,
  Form,
  Input,
  InputNumber,
  Modal,
  Popconfirm,
  Space,
  Switch,
  Table,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import {
  CopyOutlined,
  EditOutlined,
  KeyOutlined,
  PlusOutlined,
  ReloadOutlined,
  SafetyCertificateOutlined,
} from '@ant-design/icons';
import { apiRequest } from '../api';
import { formatTime } from '../constants';

const { Text, Paragraph } = Typography;

export async function copyText(text) {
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
  if (!ok) throw new Error('浏览器不支持自动复制，请手动选择 Key 复制');
}

function ActiveKeyCell({ app }) {
  const active = (app.keys || []).find((key) => key.active);
  if (!active) {
    return <Tag color="red">无有效 Key</Tag>;
  }
  return (
    <Space size={6}>
      <Tag color="green">{active.prefix}…</Tag>
      <Tooltip title={`创建于 ${formatTime(active.created_at)}`}>
        <Text type="secondary" style={{ fontSize: 12 }}>
          已签发
        </Text>
      </Tooltip>
    </Space>
  );
}

export default function PartnerApps({ user }) {
  const { message } = AntApp.useApp();
  const [form] = Form.useForm();
  const [editForm] = Form.useForm();
  const [apps, setApps] = useState([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState(null);
  const [createOpen, setCreateOpen] = useState(false);
  const [editing, setEditing] = useState(null);
  const [saving, setSaving] = useState(false);
  const [secretOpen, setSecretOpen] = useState(false);
  const [secret, setSecret] = useState(null);
  const [secretAppName, setSecretAppName] = useState('');
  const [secretTitle, setSecretTitle] = useState('');

  const loadApps = async (silent = false) => {
    if (!silent) setLoading(true);
    try {
      const data = await apiRequest('/api/v1/admin/partner-apps', { user });
      setApps(data?.items || []);
      setError(null);
    } catch (requestError) {
      setError(requestError);
      if (!silent) message.error(`加载第三方应用失败：${requestError.message}`);
    } finally {
      if (!silent) setLoading(false);
    }
  };

  useEffect(() => {
    loadApps();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [user]);

  const openCreate = () => {
    form.resetFields();
    form.setFieldsValue({ enabled: true, rate_limit_per_minute: 60, max_in_flight: 3 });
    setCreateOpen(true);
  };

  const openEdit = (app) => {
    setEditing(app);
    editForm.resetFields();
    editForm.setFieldsValue({
      name: app.name,
      description: app.description || '',
      rate_limit_per_minute: app.rate_limit_per_minute,
      max_in_flight: app.max_in_flight,
      enabled: app.enabled,
    });
  };

  const showSecret = (apiKey, appName, title) => {
    setSecret(apiKey);
    setSecretAppName(appName);
    setSecretTitle(title);
    setSecretOpen(true);
  };

  const handleCreate = async () => {
    const values = await form.validateFields();
    setSaving(true);
    try {
      const created = await apiRequest('/api/v1/admin/partner-apps', {
        user,
        method: 'POST',
        body: values,
      });
      setCreateOpen(false);
      message.success('第三方应用已创建，Key 仅显示一次');
      showSecret(created.api_key, created.app?.name || values.name, '应用创建成功');
      loadApps(true);
    } catch (requestError) {
      message.error(`创建失败：${requestError.message}`);
    } finally {
      setSaving(false);
    }
  };

  const handleEdit = async () => {
    const values = await editForm.validateFields();
    setSaving(true);
    try {
      await apiRequest(`/api/v1/admin/partner-apps/${editing.id}`, {
        user,
        method: 'PATCH',
        body: values,
      });
      message.success('第三方应用已更新');
      setEditing(null);
      loadApps(true);
    } catch (requestError) {
      message.error(`更新失败：${requestError.message}`);
    } finally {
      setSaving(false);
    }
  };

  const rotateKey = async (app) => {
    try {
      const issued = await apiRequest(`/api/v1/admin/partner-apps/${app.id}/keys`, {
        user,
        method: 'POST',
        body: {},
      });
      showSecret(issued.api_key, app.name, '新 Key 已签发（旧 Key 已撤销）');
      loadApps(true);
    } catch (requestError) {
      message.error(`签发失败：${requestError.message}`);
    }
  };

  const revokeKeys = async (app) => {
    try {
      await apiRequest(`/api/v1/admin/partner-apps/${app.id}/revoke`, {
        user,
        method: 'POST',
        body: {},
      });
      message.success('该应用所有 Key 已撤销');
      loadApps(true);
    } catch (requestError) {
      message.error(`撤销失败：${requestError.message}`);
    }
  };

  const toggleEnabled = async (app, enabled) => {
    try {
      await apiRequest(`/api/v1/admin/partner-apps/${app.id}`, {
        user,
        method: 'PATCH',
        body: { enabled },
      });
      message.success(enabled ? '应用已启用' : '应用已停用，现有 Key 将无法调用');
      loadApps(true);
    } catch (requestError) {
      message.error(`更新失败：${requestError.message}`);
    }
  };

  const columns = [
    {
      title: '应用',
      key: 'name',
      render: (_, app) => (
        <Space direction="vertical" size={0}>
          <Text strong>{app.name}</Text>
          <Text type="secondary" style={{ fontSize: 12 }}>
            {app.id}
          </Text>
          {app.description ? (
            <Text type="secondary" style={{ fontSize: 12 }}>
              {app.description}
            </Text>
          ) : null}
        </Space>
      ),
    },
    {
      title: '状态',
      dataIndex: 'enabled',
      key: 'enabled',
      width: 90,
      render: (enabled) => <Tag color={enabled ? 'green' : 'default'}>{enabled ? '启用' : '停用'}</Tag>,
    },
    {
      title: '有效 Key',
      key: 'key',
      width: 150,
      render: (_, app) => <ActiveKeyCell app={app} />,
    },
    {
      title: '限流/在途',
      key: 'limits',
      width: 140,
      render: (_, app) => (
        <Text type="secondary">
          {app.rate_limit_per_minute}/分 · 在途 {app.max_in_flight}
        </Text>
      ),
    },
    {
      title: '最近使用',
      key: 'last_used',
      width: 170,
      render: (_, app) => {
        const active = (app.keys || []).find((key) => key.active);
        return active?.last_used_at ? formatTime(active.last_used_at) : '—';
      },
    },
    {
      title: '检查数',
      dataIndex: 'check_count',
      key: 'check_count',
      width: 80,
    },
    {
      title: '操作',
      key: 'actions',
      width: 260,
      render: (_, app) => (
        <Space size={4} wrap>
          <Button size="small" type="link" icon={<ReloadOutlined />} onClick={() => rotateKey(app)}>
            轮换 Key
          </Button>
          <Popconfirm
            title="撤销该应用所有 Key？"
            description="调用方会立即收到 401，需要重新签发并替换配置。"
            okText="撤销"
            cancelText="取消"
            onConfirm={() => revokeKeys(app)}
          >
            <Button size="small" type="link" danger icon={<KeyOutlined />}>
              撤销 Key
            </Button>
          </Popconfirm>
          <Button size="small" type="link" icon={<EditOutlined />} onClick={() => openEdit(app)}>
            编辑
          </Button>
          <Switch
            size="small"
            checked={app.enabled}
            checkedChildren="启用"
            unCheckedChildren="停用"
            onChange={(checked) => toggleEnabled(app, checked)}
          />
        </Space>
      ),
    },
  ];

  return (
    <Space direction="vertical" size={16} style={{ width: '100%' }}>
      {error ? (
        <Alert
          type="error"
          showIcon
          message="无法读取第三方应用"
          description={error.message}
          action={<Button onClick={() => loadApps()}>重试</Button>}
        />
      ) : null}
      <Card
        title={
          <Space size={8}>
            <SafetyCertificateOutlined />
            <span>第三方应用与 Bearer Key</span>
          </Space>
        }
        extra={
          <Space>
            <Button icon={<ReloadOutlined />} onClick={() => loadApps()} loading={loading}>
              刷新
            </Button>
            <Button type="primary" icon={<PlusOutlined />} onClick={openCreate}>
              新增应用
            </Button>
          </Space>
        }
      >
        <Alert
          type="warning"
          showIcon
          style={{ marginBottom: 16 }}
          message="Key 只在创建/轮换时显示一次"
          description="服务端只保存 SHA-256 哈希。请把 Key 存入调用方服务端密钥管理系统；不要写进前端、日志、截图或 Git。"
        />
        <Table
          rowKey="id"
          loading={loading}
          columns={columns}
          dataSource={apps}
          pagination={false}
          scroll={{ x: 1100 }}
          locale={{ emptyText: '还没有第三方应用。点击「新增应用」签发第一个 Key。' }}
        />
      </Card>

      <Modal
        open={createOpen}
        title="新增第三方应用"
        okText="创建并签发 Key"
        cancelText="取消"
        confirmLoading={saving}
        onOk={handleCreate}
        onCancel={() => setCreateOpen(false)}
        destroyOnClose
      >
        <Form form={form} layout="vertical" preserve={false}>
          <Form.Item name="name" label="应用名称" rules={[{ required: true, message: '请输入应用名称' }]}>
            <Input maxLength={120} placeholder="例如：合作方 A 节点检测" />
          </Form.Item>
          <Form.Item name="description" label="说明">
            <Input.TextArea rows={2} maxLength={300} placeholder="可选：用途、联系人、回调系统" />
          </Form.Item>
          <Space size={16} style={{ width: '100%' }}>
            <Form.Item name="rate_limit_per_minute" label="每分钟请求上限" rules={[{ required: true }]}>
              <InputNumber min={1} max={6000} style={{ width: 180 }} />
            </Form.Item>
            <Form.Item name="max_in_flight" label="在途任务上限" rules={[{ required: true }]}>
              <InputNumber min={1} max={100} style={{ width: 180 }} />
            </Form.Item>
          </Space>
          <Form.Item name="enabled" label="立即启用" valuePropName="checked">
            <Switch />
          </Form.Item>
        </Form>
      </Modal>

      <Modal
        open={Boolean(editing)}
        title="编辑第三方应用"
        okText="保存"
        cancelText="取消"
        confirmLoading={saving}
        onOk={handleEdit}
        onCancel={() => setEditing(null)}
        destroyOnClose
      >
        <Form form={editForm} layout="vertical" preserve={false}>
          <Form.Item name="name" label="应用名称" rules={[{ required: true, message: '请输入应用名称' }]}>
            <Input maxLength={120} />
          </Form.Item>
          <Form.Item name="description" label="说明">
            <Input.TextArea rows={2} maxLength={300} />
          </Form.Item>
          <Space size={16} style={{ width: '100%' }}>
            <Form.Item name="rate_limit_per_minute" label="每分钟请求上限" rules={[{ required: true }]}>
              <InputNumber min={1} max={6000} style={{ width: 180 }} />
            </Form.Item>
            <Form.Item name="max_in_flight" label="在途任务上限" rules={[{ required: true }]}>
              <InputNumber min={1} max={100} style={{ width: 180 }} />
            </Form.Item>
          </Space>
          <Form.Item name="enabled" label="启用" valuePropName="checked">
            <Switch />
          </Form.Item>
        </Form>
      </Modal>

      <Modal
        open={secretOpen}
        title={secretTitle || 'Bearer Key'}
        okText="我已保存，关闭"
        cancelButtonProps={{ style: { display: 'none' } }}
        onOk={() => {
          setSecretOpen(false);
          setSecret(null);
        }}
        onCancel={() => {
          setSecretOpen(false);
          setSecret(null);
        }}
        width={680}
      >
        <Space direction="vertical" size={12} style={{ width: '100%' }}>
          <Alert
            type="warning"
            showIcon
            message="只显示这一次"
            description={`${secretAppName} 的 Bearer Key 不会再次显示，关闭后只能轮换。`}
          />
          <Paragraph
            copyable={{
              text: secret || '',
              icon: [<CopyOutlined key="copy" />, <CopyOutlined key="copied" />],
              tooltips: ['复制 Key', '已复制'],
            }}
            code
            style={{ wordBreak: 'break-all', marginBottom: 0 }}
          >
            {secret}
          </Paragraph>
          <Text type="secondary">
            调用示例：<Text code>Authorization: Bearer &lt;api_key&gt;</Text>；Kubernetes/Compose 中请使用 Secret 注入。
          </Text>
        </Space>
      </Modal>
    </Space>
  );
}
