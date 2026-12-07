import { useEffect, useState } from 'react';
import {
  Alert,
  App as AntApp,
  Button,
  Card,
  Col,
  Form,
  Input,
  InputNumber,
  Row,
  Segmented,
  Select,
  Space,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import { CloudServerOutlined, ExperimentOutlined, ReloadOutlined, SendOutlined } from '@ant-design/icons';
import { apiRequest } from '../api';
import { DEMO_NODE_LINK } from '../constants';

const { Text } = Typography;

const MODE_OPTIONS = [
  { label: 'TCP', value: 'tcp' },
  { label: '代理', value: 'proxy' },
  { label: 'TCP+代理', value: 'both' },
];

export default function CreateJobForm({ user, onCreated }) {
  const { message } = AntApp.useApp();
  const [form] = Form.useForm();
  const [agents, setAgents] = useState([]);
  const [agentsLoading, setAgentsLoading] = useState(false);
  const [submitting, setSubmitting] = useState(false);

  const loadAgents = async () => {
    setAgentsLoading(true);
    try {
      const data = await apiRequest('/api/v1/agents', { user });
      setAgents(data?.items || []);
    } catch (error) {
      message.error(`加载检测服务器失败：${error.message}`);
    } finally {
      setAgentsLoading(false);
    }
  };

  useEffect(() => {
    loadAgents();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [user]);

  const handleSubmit = async (values) => {
    const nodes = String(values.nodes || '')
      .split(/\r?\n/)
      .map((line) => line.trim())
      .filter(Boolean);
    if (nodes.length === 0) {
      message.warning('请至少输入一条完整的节点分享链接');
      return;
    }
    setSubmitting(true);
    try {
      const job = await apiRequest('/api/v1/jobs', {
        user,
        method: 'POST',
        body: {
          agent_id: values.agent_id,
          nodes,
          mode: values.mode,
          concurrency: values.concurrency,
        },
      });
      message.success('任务已创建，正在后台检测');
      form.setFieldValue('nodes', '');
      onCreated?.(job.id);
    } catch (error) {
      message.error(error.message);
    } finally {
      setSubmitting(false);
    }
  };

  const fillDemoNode = () => {
    form.setFieldValue('nodes', DEMO_NODE_LINK);
    message.info('已填入本机演示节点；如需检测真实节点，请替换为真实分享链接');
  };

  return (
    <Card
      title={
        <Space>
          <ExperimentOutlined />
          <span>新建检测任务</span>
        </Space>
      }
      extra={<Tag color="blue">异步检测</Tag>}
      className="panel-card"
    >
      <Form
        form={form}
        layout="vertical"
        requiredMark={false}
        initialValues={{ mode: 'both', concurrency: 5 }}
        onFinish={handleSubmit}
      >
        <Row gutter={16}>
          <Col xs={24} lg={9}>
            <Form.Item
              name="agent_id"
              label="检测服务器"
              rules={[{ required: true, message: '请选择检测服务器' }]}
              extra="任务提交、进度和结果都只由这台 Agent 处理。"
            >
              <Select
                showSearch
                placeholder="选择香港 / 日本 / 美国服务器"
                loading={agentsLoading}
                optionFilterProp="label"
                options={agents.map((agent) => ({
                  value: agent.id,
                  label: `${agent.display_name}（${agent.region}）`,
                }))}
                suffixIcon={<CloudServerOutlined />}
                notFoundContent={agentsLoading ? '加载中…' : '暂无已启用服务器'}
              />
            </Form.Item>
            {!agentsLoading && agents.length === 0 && (
              <Alert
                type="warning"
                showIcon
                style={{ marginBottom: 16 }}
                message="暂无已启用的检测服务器"
                description="请管理员先到「Agent 管理」新增并启用 Agent。"
              />
            )}

            <Row gutter={16}>
              <Col span={15}>
                <Form.Item name="mode" label="检测模式">
                  <Segmented block size="middle" options={MODE_OPTIONS} className="mode-segmented" />
                </Form.Item>
              </Col>
              <Col span={9}>
                <Form.Item
                  name="concurrency"
                  label={
                    <Space size={4}>
                      <span>并发数</span>
                      <Tooltip title="按节点数计算；1 表示按输入顺序串行。both 模式下每个节点的两项检测合占一个名额。">
                        <Text type="secondary" style={{ cursor: 'help' }}>
                          ?
                        </Text>
                      </Tooltip>
                    </Space>
                  }
                  rules={[{ required: true, message: '请输入并发数' }]}
                >
                  <InputNumber min={1} max={64} style={{ width: '100%' }} />
                </Form.Item>
              </Col>
            </Row>

            <Space size={6} wrap className="mode-hint">
              <Tag bordered={false}>TCP：入口握手</Tag>
              <Tag bordered={false}>代理：经节点访问测试网址</Tag>
              <Tag bordered={false}>both：两项分别返回</Tag>
            </Space>
          </Col>

          <Col xs={24} lg={15}>
            <Form.Item
              name="nodes"
              label={
                <Space>
                  <span>节点分享链接</span>
                  <Tooltip title="只接受完整分享链接；裸 IP:端口 会按格式错误返回。">
                    <Text type="secondary" style={{ fontWeight: 400 }}>
                      支持 VLESS / VMess / SOCKS5
                    </Text>
                  </Tooltip>
                </Space>
              }
              rules={[{ required: true, message: '请输入节点分享链接' }]}
              extra={
                <Space split="·" wrap size={4}>
                  <span>每行一条，支持批量提交</span>
                  <span>格式错误或不支持的协议会逐条返回，不影响其他节点</span>
                </Space>
              }
            >
              <Input.TextArea
                rows={7}
                spellCheck={false}
                placeholder={`vless://uuid@example.com:443?encryption=none&security=tls#HK-1\nsocks5://user:pass@203.0.113.10:1080#SOCKS\nvmess://eyJhZGQiOi...`}
                className="node-textarea"
              />
            </Form.Item>
          </Col>
        </Row>

        <div className="form-actions">
          <Space wrap>
            <Button type="primary" htmlType="submit" icon={<SendOutlined />} loading={submitting}>
              开始检测
            </Button>
            <Button
              onClick={() => {
                form.resetFields();
              }}
            >
              重置
            </Button>
            <Button type="dashed" icon={<ExperimentOutlined />} onClick={fillDemoNode}>
              填入本地演示节点
            </Button>
            <Button
              type="text"
              icon={<ReloadOutlined />}
              loading={agentsLoading}
              onClick={loadAgents}
            >
              刷新服务器
            </Button>
          </Space>
          <Text type="secondary" className="submit-hint">
            创建后立即返回 job_id，进度与逐条结果可在下方任务中查看
          </Text>
        </div>
      </Form>
    </Card>
  );
}
