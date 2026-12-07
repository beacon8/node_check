import { useEffect, useMemo, useState } from 'react';
import {
  Alert,
  App as AntApp,
  Button,
  Descriptions,
  Drawer,
  Empty,
  Progress,
  Result,
  Space,
  Spin,
  Statistic,
  Table,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import { ReloadOutlined } from '@ant-design/icons';
import { apiRequest } from '../api';
import {
  checkFailureMeta,
  ERROR_LABELS,
  formatTime,
  JOB_STATUS,
  MODE_LABELS,
  resultFailureMeta,
} from '../constants';

const { Text, Paragraph } = Typography;

function statusMeta(status) {
  return JOB_STATUS[status] || { color: 'default', label: status || '未知' };
}

function CheckCell({ detail, isProxy = false }) {
  if (!detail) return <Text type="secondary">—</Text>;
  if (detail.ok) {
    const cold = Number(detail.cold_latency_ms || 0);
    const reused = Boolean(detail.reused_connection);
    const tooltip = isProxy
      ? reused
        ? `同连接多次采样取最低；冷启动完整请求 ${cold || '—'} ms`
        : `未能复用连接，本次包含新建连接；冷启动 ${cold || '—'} ms`
      : '连接成功';
    return (
      <Tooltip title={tooltip}>
        <Space direction="vertical" size={0}>
          <Tag color="success">{detail.latency_ms} ms</Tag>
          {isProxy && cold > 0 && (
            <Text type="secondary" style={{ fontSize: 11 }}>
              冷 {cold} ms
            </Text>
          )}
        </Space>
      </Tooltip>
    );
  }
  const meta = checkFailureMeta(detail, isProxy);
  return (
    <Tooltip
      title={
        <div style={{ maxWidth: 340, whiteSpace: 'normal' }}>
          <div style={{ fontWeight: 600, marginBottom: 4 }}>{meta.title}</div>
          <div>{meta.description}</div>
          {detail.error && (
            <div style={{ marginTop: 6, opacity: 0.75, fontSize: 12 }}>
              技术信息：{detail.error}
            </div>
          )}
        </div>
      }
    >
      <Tag color={detail.error_code === 'timeout' ? 'warning' : 'error'}>
        {meta.label}
      </Tag>
    </Tooltip>
  );
}

export default function JobDetail({ open, jobId, user, isAdmin, onClose }) {
  const { message } = AntApp.useApp();
  const [job, setJob] = useState(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState(null);
  const [reloadKey, setReloadKey] = useState(0);

  useEffect(() => {
    if (!open || !jobId) return undefined;
    let cancelled = false;
    let timer = null;
    setJob(null);
    setError(null);
    setLoading(true);

    const load = async () => {
      try {
        const data = await apiRequest(`/api/v1/jobs/${jobId}`, { user });
        if (cancelled) return;
        setJob(data);
        setError(null);
        setLoading(false);
        if (data.status === 'queued' || data.status === 'running') {
          timer = setTimeout(load, 1200);
        }
      } catch (requestError) {
        if (cancelled) return;
        setError(requestError);
        setLoading(false);
        timer = setTimeout(load, 4000);
      }
    };
    load();

    return () => {
      cancelled = true;
      if (timer) clearTimeout(timer);
      setLoading(false);
    };
  }, [open, jobId, user, reloadKey]);

  const results = useMemo(() => {
    if (!job?.results) return [];
    return [...job.results].sort((a, b) => a.index - b.index);
  }, [job]);

  const stats = useMemo(() => {
    const success = results.filter((item) => item.ok).length;
    return {
      success,
      failed: results.length - success,
      pending: Math.max(0, (job?.total || 0) - results.length),
    };
  }, [job?.total, results]);

  const columns = [
    {
      title: '序号',
      dataIndex: 'index',
      width: 72,
      render: (value) => <Text strong>#{value}</Text>,
    },
    {
      title: '节点',
      key: 'node',
      width: 280,
      render: (_, record) => {
        if (record.error_code === 'invalid_link' || record.error_code === 'unsupported_protocol') {
          return (
            <Space direction="vertical" size={0}>
              <Text type="secondary">未解析</Text>
              {record.protocol && <Text type="secondary">{record.protocol}</Text>}
            </Space>
          );
        }
        return (
          <Space direction="vertical" size={0}>
            <Space size={6} wrap>
              <Tag bordered={false} color="blue">
                {(record.protocol || '').toUpperCase() || '节点'}
              </Tag>
              <Text>{record.name || '未命名节点'}</Text>
            </Space>
            <Tooltip title={record.input || ''}>
              <Text type="secondary" className="job-id" style={{ fontSize: 12 }}>
                {record.server ? `${record.server}:${record.port}` : '—'}
              </Text>
            </Tooltip>
          </Space>
        );
      },
    },
    {
      title: 'TCP',
      key: 'tcp',
      width: 140,
      render: (_, record) => <CheckCell detail={record.tcp} />,
    },
    {
      title: '代理请求',
      key: 'proxy',
      width: 150,
      render: (_, record) => <CheckCell detail={record.proxy} isProxy />,
    },
    {
      title: '结果',
      dataIndex: 'ok',
      width: 90,
      render: (value, record) => (
        <Tag color={value ? 'success' : 'error'}>
          {value ? '可用' : resultFailureMeta(record).label}
        </Tag>
      ),
    },
    {
      title: '说明',
      key: 'error',
      render: (_, record) => {
        if (record.ok) return <Text type="secondary">—</Text>;
        const meta = resultFailureMeta(record);
        return (
          <Tooltip
            title={
              <div style={{ maxWidth: 360, whiteSpace: 'normal' }}>
                <div style={{ fontWeight: 600, marginBottom: 4 }}>{meta.title}</div>
                <div>{meta.description}</div>
                {record.error && (
                  <div style={{ marginTop: 6, opacity: 0.75, fontSize: 12 }}>
                    技术信息：{record.error}
                  </div>
                )}
              </div>
            }
          >
            <Text type="danger" ellipsis style={{ maxWidth: 300 }}>
              {meta.description}
            </Text>
          </Tooltip>
        );
      },
    },
  ];

  const meta = statusMeta(job?.status);
  const percent = job?.total ? Math.round((job.completed / job.total) * 100) : 0;
  const title = (
    <Space wrap>
      <span>任务详情</span>
      {job && (
        <>
          <Tag color={meta.color}>{meta.label}</Tag>
          <Text type="secondary" copyable={{ text: job.id }} className="job-id" style={{ fontSize: 12 }}>
            {job.id}
          </Text>
        </>
      )}
    </Space>
  );

  return (
    <Drawer
      title={title}
      open={open}
      onClose={onClose}
      width="min(1000px, 96vw)"
      destroyOnHidden
      extra={
        <Button
          size="small"
          icon={<ReloadOutlined />}
          onClick={() => {
            setReloadKey((value) => value + 1);
            message.success('已触发刷新');
          }}
        >
          刷新
        </Button>
      }
    >
      {loading && !job && (
        <div className="drawer-loading">
          <Spin tip="正在向 Agent 查询任务…" size="large">
            <div style={{ height: 120 }} />
          </Spin>
        </div>
      )}

      {!loading && error && !job && (
        <Result
          status="warning"
          title="暂时无法读取任务"
          subTitle={error.message}
          extra={
            <Button type="primary" onClick={() => setReloadKey((value) => value + 1)}>
              重试
            </Button>
          }
        />
      )}

      {job && (
        <Space direction="vertical" size={16} style={{ width: '100%' }}>
          {job.stale && (
            <Alert
              type="warning"
              showIcon
              message="Agent 暂不可达，以下为最近一次同步结果"
              description={job.agent_error || undefined}
            />
          )}
          {job.status === 'interrupted' && (
            <Alert
              type="warning"
              showIcon
              message="任务已中断"
              description="Agent 停止或重启导致任务未完整执行，未完成的节点已标记为中断。"
            />
          )}

          <Descriptions bordered size="small" column={{ xs: 1, md: 2 }}>
            <Descriptions.Item label="检测服务器">
              <Space size={4}>
                <Text strong>{job.agent_name || job.agent_id}</Text>
                <Text type="secondary">({job.region || '—'})</Text>
              </Space>
            </Descriptions.Item>
            <Descriptions.Item label="所属用户">
              {job.user_name || job.user_id}
            </Descriptions.Item>
            <Descriptions.Item label="检测模式">
              <Tag bordered={false}>{MODE_LABELS[job.mode] || job.mode}</Tag>
            </Descriptions.Item>
            <Descriptions.Item label="并发数">{job.concurrency}</Descriptions.Item>
            <Descriptions.Item label="创建时间">{formatTime(job.created_at)}</Descriptions.Item>
            <Descriptions.Item label="最近同步">{formatTime(job.last_synced_at)}</Descriptions.Item>
          </Descriptions>

          <div className="progress-block">
            <Space align="center" style={{ width: '100%', justifyContent: 'space-between' }}>
              <Text strong>
                检测进度 {job.completed} / {job.total}
              </Text>
              <Text type="secondary">{percent}%</Text>
            </Space>
            <Progress
              percent={percent}
              status={
                job.status === 'completed'
                  ? 'success'
                  : job.status === 'interrupted'
                    ? 'exception'
                    : 'active'
              }
            />
            <Space size={24} wrap>
              <Statistic title="成功" value={stats.success} valueStyle={{ color: '#16a34a', fontSize: 20 }} />
              <Statistic title="失败" value={stats.failed} valueStyle={{ color: '#dc2626', fontSize: 20 }} />
              <Statistic title="待完成" value={stats.pending} valueStyle={{ fontSize: 20 }} />
            </Space>
          </div>

          <Paragraph type="secondary" style={{ marginBottom: 0, fontSize: 12 }}>
            TCP 通过配置的 DNS（默认 223.5.5.5）解析入口后多次握手取最低，通常与 ping 接近；
            代理先预热连接，再在同一连接上多次采样取最低热延迟，与 V2RayN/Clash 口径一致。
            首次冷启动完整耗时（含 Reality/TLS 握手和节点出口建连）单独显示为“冷 xxx ms”。
            默认测试网址为 http://cp.cloudflare.com/generate_204。
          </Paragraph>

          {results.length === 0 ? (
            <Empty
              image={Empty.PRESENTED_IMAGE_SIMPLE}
              description={
                job.status === 'queued' || job.status === 'running'
                  ? '检测进行中，完成一条就会显示一条'
                  : '暂无结果'
              }
            />
          ) : (
            <Table
              rowKey={(record) => record.index}
              size="small"
              columns={columns}
              dataSource={results}
              pagination={false}
              scroll={{ x: 920 }}
              className="result-table"
              locale={{ emptyText: '暂无已完成结果' }}
            />
          )}

          <Paragraph type="secondary" style={{ marginBottom: 0, fontSize: 12 }}>
            {isAdmin
              ? '管理员可查看全部用户的任务；结果按原始输入序号对齐。'
              : '刷新页面后可重新打开本任务；结果按原始输入序号对齐，重复查询不会重复追加。'}
          </Paragraph>
        </Space>
      )}
    </Drawer>
  );
}
