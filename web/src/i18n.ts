export const t = {
  nav: {
    dashboard: "控制台",
    runs: "行动",
  },
  tabs: {
    overview: "概览",
    graph: "图谱",
    board: "板面",
    evidence: "证据",
    timeline: "时间线",
    report: "报告",
  },
  common: {
    refresh: "刷新",
    retry: "重试",
    loading: "加载中…",
    empty: "暂无数据",
    live: "实时",
    error: "加载失败",
    loadMore: "加载更多",
    noMore: "已到末尾",
  },
} as const;

export type RunTab = keyof typeof t.tabs;
