import { useEffect, useMemo, useState } from 'react';
import {
  Alert,
  App as AntApp,
  Badge,
  ConfigProvider,
  Layout,
  Select,
  Space,
  Tabs,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import zhCN from 'antd/locale/zh_CN';
import {
  ApartmentOutlined,
  CloudServerOutlined,
  ExperimentOutlined,
  RadarChartOutlined,
  SafetyCertificateOutlined,
  UnorderedListOutlined,
  UserOutlined,
} from '@ant-design/icons';
import dayjs from 'dayjs';
import 'dayjs/locale/zh-cn';
import { fetchHealth } from './api';
import { DEMO_USERS } from './constants';
import CreateJobForm from './components/CreateJobForm';
import JobTable from './components/JobTable';
import JobDetail from './components/JobDetail';
import AgentManagement from './components/AgentManagement';
import PartnerApps from './components/PartnerApps';

dayjs.locale('zh-cn');

const { Header, Content, Footer } = Layout;
const { Text } = Typography;

function initialTab() {
  const hash = window.location.hash.replace(/^#\/?/, '');
  return ['admin-jobs', 'admin-agents', 'admin-partner'].includes(hash) ? hash : 'tasks';
}

function AppContent() {
  const [user, setUser] = useState(() => {
    const stored = window.localStorage.getItem('nodecheck.demoUser');
    return DEMO_USERS.some((item) => item.value === stored) ? stored : 'u_alice';
  });
  const [activeKey, setActiveKey] = useState(initialTab);
  const [selectedJobId, setSelectedJobId] = useState(null);
  const [refreshToken, setRefreshToken] = useState(0);
  const [health, setHealth] = useState('checking');

  const isAdmin = user === 'admin';
  const currentUser = DEMO_USERS.find((item) => item.value === user) || DEMO_USERS[0];

  useEffect(() => {
    let cancelled = false;
    const check = async () => {
      try {
        await fetchHealth();
        if (!cancelled) setHealth('ok');
      } catch {
        if (!cancelled) setHealth('down');
      }
    };
    check();
    const timer = setInterval(check, 20000);
    return () => {
      cancelled = true;
      clearInterval(timer);
    };
  }, []);

  useEffect(() => {
    if (!isAdmin && activeKey.startsWith('admin-')) {
      setActiveKey('tasks');
      window.history.replaceState(null, '', '#/tasks');
    }
  }, [activeKey, isAdmin]);

  useEffect(() => {
    const onHashChange = () => {
      const key = window.location.hash.replace(/^#\/?/, '');
      const allowed =
        key === 'tasks' ||
        (isAdmin && (key === 'admin-jobs' || key === 'admin-agents' || key === 'admin-partner'));
      if (allowed) {
        setActiveKey(key);
        window.scrollTo({ top: 0, behavior: 'smooth' });
      }
    };
    window.addEventListener('hashchange', onHashChange);
    return () => window.removeEventListener('hashchange', onHashChange);
  }, [isAdmin]);

  const changeTab = (key) => {
    setActiveKey(key);
    window.history.replaceState(null, '', `#/${key}`);
    window.scrollTo({ top: 0, behavior: 'smooth' });
  };

  const changeUser = (nextUser) => {
    setUser(nextUser);
    window.localStorage.setItem('nodecheck.demoUser', nextUser);
    setSelectedJobId(null);
    setRefreshToken((value) => value + 1);
    if (nextUser !== 'admin' && activeKey.startsWith('admin-')) {
      changeTab('tasks');
    }
  };

  const handleCreated = (jobId) => {
    setSelectedJobId(jobId);
    setRefreshToken((value) => value + 1);
  };

  const tabItems = useMemo(() => {
    const items = [
      {
        key: 'tasks',
        label: (
          <Space size={6}>
            <ExperimentOutlined />
            <span>检测任务</span>
          </Space>
        ),
        children: (
          <Space direction="vertical" size={16} style={{ width: '100%' }}>
            <CreateJobForm user={user} onCreated={handleCreated} />
            <JobTable
              user={user}
              onOpen={setSelectedJobId}
              refreshToken={refreshToken}
            />
          </Space>
        ),
      },
    ];
    if (isAdmin) {
      items.push(
        {
          key: 'admin-jobs',
          label: (
            <Space size={6}>
              <UnorderedListOutlined />
              <span>全部任务</span>
            </Space>
          ),
          children: (
            <JobTable
              user={user}
              isAdmin
              onOpen={setSelectedJobId}
              refreshToken={refreshToken}
            />
          ),
        },
        {
          key: 'admin-agents',
          label: (
            <Space size={6}>
              <CloudServerOutlined />
              <span>Agent 管理</span>
            </Space>
          ),
          children: <AgentManagement user={user} />,
        },
        {
          key: 'admin-partner',
          label: (
            <Space size={6}>
              <SafetyCertificateOutlined />
              <span>第三方应用</span>
            </Space>
          ),
          children: <PartnerApps user={user} />,
        },
      );
    }
    return items;
  }, [handleCreated, isAdmin, refreshToken, user]);

  return (
    <Layout className="app-shell">
      <Header className="app-header">
        <div className="header-inner">
          <div className="brand">
            <div className="brand-logo">
              <RadarChartOutlined />
            </div>
            <div>
              <div className="brand-title">节点检测控制台</div>
              <div className="brand-subtitle">Node Check · sing-box Agent</div>
            </div>
          </div>

          <Space size={12} wrap className="header-actions">
            <Badge
              status={health === 'ok' ? 'success' : health === 'down' ? 'error' : 'processing'}
              text={
                <Text type="secondary" style={{ fontSize: 12 }}>
                  {health === 'ok' ? '业务后端正常' : health === 'down' ? '业务后端不可达' : '连接中…'}
                </Text>
              }
            />
            <Tooltip title="演示环境通过请求头模拟登录身份；正式接入时替换为现有业务系统登录态。">
              <Tag color="blue" bordered={false}>
                演示身份
              </Tag>
            </Tooltip>
            <Select
              value={user}
              onChange={changeUser}
              style={{ width: 190 }}
              suffixIcon={<UserOutlined />}
              options={DEMO_USERS.map((item) => ({
                value: item.value,
                label: `${item.label} · ${item.description}`,
              }))}
            />
          </Space>
        </div>
      </Header>

      <Content className="app-content">
        <div className="page-content">
          {health === 'down' && (
            <Alert
              type="error"
              showIcon
              style={{ marginBottom: 16 }}
              message="无法连接业务后端"
              description="请确认 nodecheck-bizdemo 正在运行，或稍后刷新页面。"
            />
          )}
          <div className="page-heading">
            <div>
              <Space size={8} align="center">
                <ApartmentOutlined />
                <span className="page-title">多服务器节点检测</span>
              </Space>
              <div className="page-subtitle">
                从指定服务器发起 TCP 与代理真连接检测，结果按原始输入序号对齐
              </div>
            </div>
            <Space size={8} wrap>
              <Tag bordered={false}>{currentUser.label}</Tag>
              <Tag color={isAdmin ? 'gold' : 'default'} bordered={false}>
                {isAdmin ? '管理员视图' : '普通用户视图'}
              </Tag>
            </Space>
          </div>

          <Tabs
            activeKey={activeKey}
            onChange={changeTab}
            items={tabItems}
            className="main-tabs"
          />
        </div>
      </Content>

      <Footer className="app-footer">
        节点检测 Agent · React + Ant Design · 演示环境（Agent 仅提供 API，正式页面接入现有业务系统）
      </Footer>

      <JobDetail
        open={!!selectedJobId}
        jobId={selectedJobId}
        user={user}
        isAdmin={isAdmin}
        onClose={() => setSelectedJobId(null)}
      />
    </Layout>
  );
}

export default function App() {
  return (
    <ConfigProvider
      locale={zhCN}
      theme={{
        token: {
          colorPrimary: '#2563eb',
          borderRadius: 8,
          colorBgLayout: '#f5f7fb',
          fontFamily:
            '-apple-system, BlinkMacSystemFont, "Segoe UI", "PingFang SC", "Hiragino Sans GB", "Microsoft YaHei", sans-serif',
        },
        components: {
          Card: { headerFontSize: 15 },
          Table: { headerBg: '#f8fafc' },
          Tabs: { titleFontSize: 14 },
        },
      }}
    >
      <AntApp>
        <AppContent />
      </AntApp>
    </ConfigProvider>
  );
}
