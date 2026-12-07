import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Alert,
  App as AntApp,
  Button,
  Card,
  Progress,
  Select,
  Space,
  Table,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import { ReloadOutlined, UnorderedListOutlined } from '@ant-design/icons';
import { apiRequest } from '../api';
import { formatTime, JOB_STATUS, MODE_LABELS, shortId } from '../constants';

const { Text } = Typography;

export default function JobTable({ user, isAdmin = false, onOpen, refreshToken = 0 }) {
  const { message } = AntApp.useApp();
  const [items, setItems] = useState([]);
  const [total, setTotal] = useState(0);
  const [loading, setLoading] = useState(false);
  const [filters, setFilters] = useState({ user_id: undefined, agent_id: undefined });
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(10);
  const [adminUsers, setAdminUsers] = useState([]);
  const [adminAgents, setAdminAgents] = useState([]);
  const loadingRef = useRef(false);

  useEffect(() => {
    if (!isAdmin) return;
    let cancelled = false;
    Promise.all([
      apiRequest('/api/v1/admin/users', { user }),
      apiRequest('/api/v1/admin/agents', { user }),
    ])
      .then(([usersData, agentsData]) => {
        if (cancelled) return;
        setAdminUsers(usersData?.items || []);
        setAdminAgents(agentsData?.items || []);
      })
      .catch((error) => {
        if (!cancelled) message.error(`加载筛选项失败：${error.message}`);
      });
    return () => {
      cancelled = true;
    };
  }, [isAdmin, user, message]);

  const load = useCallback(
    async (silent = false) => {
      if (loadingRef.current) return;
      loadingRef.current = true;
      if (!silent) setLoading(true);
      const params = new URLSearchParams();
      params.set('limit', String(pageSize));
      params.set('offset', String((page - 1) * pageSize));
      if (isAdmin && filters.user_id) params.set('user_id', filters.user_id);
      if (isAdmin && filters.agent_id) params.set('agent_id', filters.agent_id);
      // 管理员的“我的检测任务”只显示自己创建的任务；“全部任务”页展示所有用户。
      if (!isAdmin && user === 'admin') params.set('user_id', user);
      const path = `${isAdmin ? '/api/v1/admin/jobs' : '/api/v1/jobs'}?${params.toString()}`;
      try {
        const data = await apiRequest(path, { user });
        setItems(data?.items || []);
        setTotal(data?.total || 0);
      } catch (error) {
        if (!silent) message.error(`加载任务失败：${error.message}`);
      } finally {
        loadingRef.current = false;
        if (!silent) setLoading(false);
      }
    },
    [filters.agent_id, filters.user_id, isAdmin, message, page, pageSize, user],
  );

  useEffect(() => {
    load();
    const timer = setInterval(() => load(true), 5000);
    return () => clearInterval(timer);
    // refreshToken 用于外部触发立即刷新
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [load, refreshToken]);

  const columns = useMemo(() => {
    const base = [
      {
        title: '任务',
        dataIndex: 'id',
        width: 190,
        render: (value, record) => (
          <Space direction="vertical" size={0}>
            <Text strong className="job-id">
              #{shortId(value)}
            </Text>
            <Text type="secondary" style={{ fontSize: 12 }}>
              {formatTime(record.created_at)}
            </Text>
          </Space>
        ),
      },
      ...(isAdmin
        ? [
            {
              title: '用户',
              dataIndex: 'user_name',
              width: 150,
              render: (value, record) => (
                <Space direction="vertical" size={0}>
                  <span>{value || record.user_id}</span>
                  <Text type="secondary" style={{ fontSize: 12 }}>
                    {record.user_id}
                  </Text>
                </Space>
              ),
            },
          ]
        : []),
      {
        title: '检测服务器',
        dataIndex: 'agent_name',
        width: 150,
        render: (value, record) => (
          <Space direction="vertical" size={0}>
            <Text strong>{value || record.agent_id}</Text>
            <Text type="secondary" style={{ fontSize: 12 }}>
              {record.region || '—'} · {record.agent_id}
            </Text>
          </Space>
        ),
      },
      {
        title: '模式',
        dataIndex: 'mode',
        width: 110,
        render: (value) => <Tag bordered={false}>{MODE_LABELS[value] || value}</Tag>,
      },
      {
        title: '进度',
        key: 'progress',
        width: 190,
        render: (_, record) => {
          const percent =
            record.total > 0 ? Math.round((record.completed / record.total) * 100) : 0;
          return (
            <Space direction="vertical" size={2} style={{ width: '100%' }}>
              <Progress
                percent={percent}
                size="small"
                status={
                  record.status === 'completed'
                    ? 'success'
                    : record.status === 'interrupted'
                      ? 'exception'
                      : 'active'
                }
              />
              <Text type="secondary" style={{ fontSize: 12 }}>
                {record.completed} / {record.total} 个节点
              </Text>
            </Space>
          );
        },
      },
      {
        title: '状态',
        dataIndex: 'status',
        width: 100,
        render: (value) => {
          const meta = JOB_STATUS[value] || { color: 'default', label: value };
          return <Tag color={meta.color}>{meta.label}</Tag>;
        },
      },
      {
        title: '操作',
        key: 'action',
        width: 90,
        fixed: 'right',
        render: (_, record) => (
          <Button type="link" size="small" onClick={() => onOpen?.(record.id)}>
            查看结果
          </Button>
        ),
      },
    ];
    return base;
  }, [isAdmin, onOpen]);

  const userOptions = adminUsers.map((item) => ({
    value: item.id,
    label: `${item.name}（${item.id}）`,
  }));
  const agentOptions = adminAgents.map((item) => ({
    value: item.id,
    label: `${item.display_name}（${item.agent_id}）`,
  }));

  return (
    <Card
      title={
        <Space>
          <UnorderedListOutlined />
          <span>{isAdmin ? '全部检测任务' : '我的检测任务'}</span>
          <Tag bordered={false}>{total}</Tag>
        </Space>
      }
      extra={
        <Space wrap>
          {isAdmin && (
            <>
              <Select
                allowClear
                showSearch
                placeholder="按用户筛选"
                style={{ width: 190 }}
                options={userOptions}
                optionFilterProp="label"
                value={filters.user_id}
                onChange={(value) => {
                  setPage(1);
                  setFilters((prev) => ({ ...prev, user_id: value }));
                }}
              />
              <Select
                allowClear
                showSearch
                placeholder="按 Agent 筛选"
                style={{ width: 190 }}
                options={agentOptions}
                optionFilterProp="label"
                value={filters.agent_id}
                onChange={(value) => {
                  setPage(1);
                  setFilters((prev) => ({ ...prev, agent_id: value }));
                }}
              />
            </>
          )}
          <Tooltip title="列表展示最近一次同步摘要；打开详情会实时向 Agent 查询。">
            <Button icon={<ReloadOutlined />} onClick={() => load()} loading={loading}>
              刷新
            </Button>
          </Tooltip>
        </Space>
      }
      className="panel-card"
    >
      {items.some((item) => item.stale) && isAdmin && (
        <Alert
          type="warning"
          showIcon
          style={{ marginBottom: 16 }}
          message="部分任务暂时无法从 Agent 获取最新进度，当前显示最近一次同步结果。"
        />
      )}
      <Table
        rowKey="id"
        size="middle"
        loading={loading}
        columns={columns}
        dataSource={items}
        scroll={{ x: 980 }}
        locale={{ emptyText: isAdmin ? '暂无任务' : '还没有检测任务，先创建一个吧' }}
        rowClassName="clickable-row"
        onRow={(record) => ({
          onClick: () => onOpen?.(record.id),
        })}
        pagination={{
          current: page,
          pageSize,
          total,
          showSizeChanger: true,
          pageSizeOptions: [10, 20, 50],
          showTotal: (count) => `共 ${count} 个任务`,
          onChange: (nextPage, nextSize) => {
            setPage(nextPage);
            setPageSize(nextSize);
          },
        }}
      />
    </Card>
  );
}
