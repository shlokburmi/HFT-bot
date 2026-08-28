"use client";

import { motion } from "framer-motion";
import { 
  TrendingUp, 
  Target, 
  Activity, 
  Clock,
  Zap,
  Calendar,
  Loader2,
  Info
} from "lucide-react";
import { cn } from "@/lib/utils";
import { Sidebar } from "@/app/components/Sidebar";
import { DashboardHeader } from "@/app/components/DashboardHeader";
import { useState, useEffect, useMemo, useCallback } from "react";
import { 
  AreaChart, 
  Area, 
  XAxis, 
  YAxis, 
  CartesianGrid, 
  Tooltip, 
  ResponsiveContainer,
  BarChart,
  Bar,
  Rectangle
} from 'recharts';

interface AnalyticsData {
  daily_history: {
    date: string;
    pnl: number;
    volume: number;
  }[];
  sports: {
    sport: string;
    pnl: number;
    count: number;
  }[];
  summary?: {
    win_rate: number;
    total_trades: number;
    unsettled_fills_count?: number;
    settled_fills_count?: number;
    quoted_rfqs_count?: number;
  };
  external_balance_cents?: number;
}

interface UnsettledTrade {
  quote_id: string;
  quote_req_id: string;
  sport: string;
  contracts_fp: number;
  accepted_side: string;
  cost_cents: number;
  max_payout_cents: number;
  confirmed_at: string;
  legs?: any[];
  settled?: boolean;
  market_result?: string | null;
  pnl_cents?: number;
}

function InfoTooltip({ content }: { content: string }) {
  return (
    <div className="group/tooltip relative inline-block cursor-help ml-1.5 shrink-0 select-none normal-case tracking-normal">
      <Info size={10} className="text-white/20 hover:text-cyan-neon transition-colors" />
      <div className="absolute left-1/2 top-full mt-1.5 w-48 -translate-x-1/2 scale-0 group-hover/tooltip:scale-100 transition-all duration-150 origin-top bg-[#0E0E12] border border-white/10 rounded-lg p-2 text-[9px] font-mono text-white/80 shadow-2xl z-[100] pointer-events-none">
        {content}
        <div className="absolute bottom-full left-1/2 -translate-x-1/2 -mb-1 border-[4px] border-transparent border-b-[#0E0E12]" />
      </div>
    </div>
  );
}

export default function PnlAnalyticsPage() {
  const [data, setData] = useState<AnalyticsData | null>(null);
  const [loading, setLoading] = useState(true);
  const [stats, setStats] = useState<any>(null);
  const [isBotConnected, setIsBotConnected] = useState(false);
  const [mounted, setMounted] = useState(false);
  const [unsettledTrades, setUnsettledTrades] = useState<UnsettledTrade[]>([]);
  const [settledTrades, setSettledTrades] = useState<UnsettledTrade[]>([]);
  const [selectedTradeId, setSelectedTradeId] = useState<string | null>(null);
  const [decisionLogs, setDecisionLogs] = useState<any[]>([]);

  // Ledger Recon P&L Range state
  const [pnlRangeStart, setPnlRangeStart] = useState("");
  const [pnlRangeEnd, setPnlRangeEnd] = useState("");
  const [loadingRangePnL, setLoadingRangePnL] = useState(false);
  const [rangePnLData, setRangePnLData] = useState<any | null>(null);

  // Auto-select first trade (unsettled or settled) if none selected or if the selected one is no longer present
  useEffect(() => {
    const allTrades = [...unsettledTrades, ...settledTrades];
    if (allTrades.length > 0) {
      const stillExists = allTrades.some(t => t.quote_id === selectedTradeId);
      if (!stillExists) {
        setSelectedTradeId(allTrades[0].quote_id);
      }
    } else {
      setSelectedTradeId(null);
    }
  }, [unsettledTrades, settledTrades, selectedTradeId]);

  useEffect(() => {
    let isMounted = true;
    let eventSource: EventSource | null = null;

    async function init() {
      try {
        const res = await fetch("/api/bot/analytics");
        if (!isMounted) return;
        if (res.ok) {
          const d = await res.json();
          if (isMounted) {
            setData(d);
          }
        }
      } catch (err) {
        console.error("Failed to fetch analytics:", err);
      } finally {
        if (isMounted) {
          setLoading(false);
          setMounted(true);
        }
      }

      if (!isMounted) return;

      // Establish persistent SSE listener using the unmount guard pattern
      eventSource = new EventSource("/api/bot/stream");

      eventSource.addEventListener("stats", (e) => {
        if (!isMounted) {
          eventSource?.close();
          return;
        }
        try {
          const parsedStats = JSON.parse(e.data);
          setStats(parsedStats);
          setIsBotConnected(true);
        } catch (err) {}
      });

      eventSource.addEventListener("analytics", (e) => {
        if (!isMounted) {
          eventSource?.close();
          return;
        }
        try {
          const parsedAnalytics = JSON.parse(e.data);
          setData(parsedAnalytics);
        } catch (err) {}
      });

      eventSource.addEventListener("unsettled", (e) => {
        if (!isMounted) {
          eventSource?.close();
          return;
        }
        try {
          const parsedUnsettled = JSON.parse(e.data);
          setUnsettledTrades(parsedUnsettled || []);
        } catch (err) {}
      });

      eventSource.addEventListener("settled", (e) => {
        if (!isMounted) {
          eventSource?.close();
          return;
        }
        try {
          const parsedSettled = JSON.parse(e.data);
          setSettledTrades(parsedSettled || []);
        } catch (err) {}
      });

      eventSource.addEventListener("logs", (e) => {
        if (!isMounted) {
          eventSource?.close();
          return;
        }
        try {
          const parsedLogs = JSON.parse(e.data);
          setDecisionLogs(parsedLogs || []);
        } catch (err) {}
      });

      eventSource.onerror = (err) => {
        if (isMounted) {
          setIsBotConnected(false);
          setStats(null);
        }
      };
    }

    init();

    return () => {
      isMounted = false;
      if (eventSource) {
        eventSource.close();
      }
    };
  }, []);

  const dailyHistory = data?.daily_history || [];
  const totalPnL = dailyHistory.reduce((acc, curr) => acc + curr.pnl, 0) || 0;
  const totalVolume = dailyHistory.reduce((acc, curr) => acc + curr.volume, 0) || 0;
  const avgTrade = totalVolume > 0 ? (totalPnL / totalVolume) * 100 : 0;
  const isHalted = stats?.circuit_breakers?.global_halt || false;

  const [reportPeriod, setReportPeriod] = useState<"all" | "today" | "7d" | "30d">("all");

  const filteredTradesForReport = useMemo(() => {
    if (!settledTrades) return [];
    const now = new Date();
    return settledTrades.filter((t) => {
      if (!t.confirmed_at) return reportPeriod === "all";
      const tradeDate = new Date(t.confirmed_at);
      const diffTime = Math.abs(now.getTime() - tradeDate.getTime());
      const diffDays = Math.ceil(diffTime / (1000 * 60 * 60 * 24));
      
      if (reportPeriod === "today") {
        const todayMidnight = new Date(now.getFullYear(), now.getMonth(), now.getDate());
        return tradeDate >= todayMidnight;
      }
      if (reportPeriod === "7d") {
        return diffDays <= 7;
      }
      if (reportPeriod === "30d") {
        return diffDays <= 30;
      }
      return true;
    });
  }, [settledTrades, reportPeriod]);

  const reportMetrics = useMemo(() => {
    const trades = filteredTradesForReport;
    const total = trades.length;
    let profitCount = 0;
    let lossCount = 0;
    let totalPnLCents = 0;
    let totalVolumeCents = 0;
    let maxWinCents = 0;
    let maxLossCents = 0;
    let grossProfitCents = 0;
    let grossLossCents = 0;

    trades.forEach((t) => {
      const pnl = t.pnl_cents || 0;
      const vol = t.cost_cents || 0;
      totalPnLCents += pnl;
      totalVolumeCents += vol;

      if (pnl > 0) {
        profitCount++;
        grossProfitCents += pnl;
        if (pnl > maxWinCents) maxWinCents = pnl;
      } else if (pnl < 0) {
        lossCount++;
        grossLossCents += Math.abs(pnl);
        if (pnl < maxLossCents) maxLossCents = pnl;
      }
    });

    const winRate = total > 0 ? (profitCount / total) * 100 : 0;
    const profitFactor = grossLossCents > 0 ? grossProfitCents / grossLossCents : grossProfitCents > 0 ? 99.9 : 0;
    const returnOnTrade = totalVolumeCents > 0 ? (totalPnLCents / totalVolumeCents) * 100 : 0;

    return {
      total,
      profitCount,
      lossCount,
      totalPnLCents,
      totalVolumeCents,
      maxWinCents,
      maxLossCents,
      winRate,
      profitFactor,
      returnOnTrade,
      grossProfitCents,
      grossLossCents
    };
  }, [filteredTradesForReport]);

  const quotedCount = useMemo(() => {
    if (reportPeriod === "all") {
      return data?.summary?.quoted_rfqs_count || 0;
    }
    const now = new Date();
    const filtered = decisionLogs.filter((log) => {
      if (!log.received_at) return false;
      const logDate = new Date(log.received_at);
      const diffTime = Math.abs(now.getTime() - logDate.getTime());
      const diffDays = Math.ceil(diffTime / (1000 * 60 * 60 * 24));
      
      if (reportPeriod === "today") {
        const todayMidnight = new Date(now.getFullYear(), now.getMonth(), now.getDate());
        return logDate >= todayMidnight;
      }
      if (reportPeriod === "7d") {
        return diffDays <= 7;
      }
      if (reportPeriod === "30d") {
        return diffDays <= 30;
      }
      return true;
    });
    return filtered.filter(l => l.quoted).length;
  }, [decisionLogs, reportPeriod, data]);

  const handleQueryRangePnL = useCallback(async () => {
    setLoadingRangePnL(true);
    try {
      let url = "/api/bot/analytics/pnl";
      const params = new URLSearchParams();
      if (pnlRangeStart) params.append("start_date", pnlRangeStart);
      if (pnlRangeEnd) params.append("end_date", pnlRangeEnd);
      
      const res = await fetch(`${url}?${params.toString()}`);
      if (res.ok) {
        const data = await res.json();
        setRangePnLData(data);
      }
    } catch (err) {
      console.error("Failed to query range P&L:", err);
    } finally {
      setLoadingRangePnL(false);
    }
  }, [pnlRangeStart, pnlRangeEnd]);

  useEffect(() => {
    handleQueryRangePnL();
  }, [handleQueryRangePnL]);

  const handleSaveConfig = async (key: string, value: string) => {
    try {
      await fetch("/api/bot/config", {
        method: "POST",
        body: JSON.stringify({ key, value }),
      });
    } catch (err) {
      console.error("Save failed:", err);
    }
  };

  const formatCurrency = (cents: number) => {
    return new Intl.NumberFormat("en-US", {
      style: "currency",
      currency: "USD",
    }).format(cents / 100);
  };

  return (
    <div className="flex bg-[#08080A] text-foreground h-screen overflow-hidden font-display">
      <Sidebar />

      <main className="flex-1 flex flex-col h-screen overflow-hidden">
        <DashboardHeader 
          title="Performance Analytics" 
          latency={stats ? stats.safety.ws_latency_ms?.toFixed(1) || "..." : null} 
          status={!isBotConnected ? "DISCONNECTED" : isHalted ? "SUSPENDED" : "OPERATIONAL"}
          balance={stats?.external_balance_cents}
          uptime={stats?.uptime_seconds}
          throughput={stats?.trackers?.throughput}
          queuePressure={stats?.trackers?.queue_pressure}
          memory={stats?.memory_mb}
          tickers={stats?.trackers?.price_cache}
          isHalted={isHalted}
          isBotConnected={isBotConnected}
          onHaltToggle={() => handleSaveConfig("circuit:global", isHalted ? "OK" : "HALT")}
        />

        <div className="flex-1 p-5 flex flex-col gap-4 overflow-hidden min-h-0">
          {/* Summary Grid */}
          <div className="grid grid-cols-4 gap-4 shrink-0">
            <SummaryCard 
              label="Net Profit/Loss" 
              value={formatCurrency(totalPnL)} 
              icon={TrendingUp}
              color={totalPnL >= 0 ? "green" : "magenta"}
              status={totalPnL >= 0 ? "PROFIT" : "LOSS"}
              tooltip="Cumulative realized profit or loss generated by the bot from settled trades."
            />
            <SummaryCard 
              label="Trading Volume" 
              value={formatCurrency(totalVolume)} 
              icon={Activity}
              color="cyan"
              status="VOLUME"
              tooltip="Total money/premium spent by customers to purchase quotes generated by our bot."
            />
            <SummaryCard 
              label="Return on Trade" 
              value={`${avgTrade.toFixed(2)}%`} 
              icon={Target}
              color={avgTrade >= 0 ? "green" : "magenta"}
              status="EDGE"
              tooltip="Percentage of net profit earned relative to the total trading volume (premium spent by users)."
            />
            <SummaryCard 
              label="Win Rate" 
              value={`${data?.summary?.win_rate?.toFixed(1) || "0.0"}%`} 
              icon={Target}
              color="green"
              status={`${data?.summary?.total_trades || 0} FILLS`}
              tooltip="Percentage of settled fills where the bot successfully kept the premium, relative to total trades."
            />
          </div>

          {/* Ledger P&L Audit & Date Range Recon */}
          <motion.div
            initial={{ opacity: 0, y: 10 }}
            animate={{ opacity: 1, y: 0 }}
            className="glass-card border border-white/5 p-4 rounded-2xl flex flex-col gap-3 shrink-0"
          >
            <div className="flex items-center justify-between">
              <div>
                <h3 className="text-[10px] font-black uppercase tracking-[0.3em] text-cyan-neon mb-0.5 italic font-mono">
                  Ledger Reconciliation
                </h3>
                <h2 className="text-sm font-black tracking-tighter uppercase italic text-white flex items-center gap-1.5">
                  Dynamic Interval P&L Audit
                  <InfoTooltip content="Calculates true performance between two arbitrary historical balance snapshots, subtracting manual transfers." />
                </h2>
              </div>
              <div className="flex items-center gap-2 text-xs">
                <div className="flex items-center gap-1 bg-white/[0.02] border border-white/5 rounded-lg px-2 py-1">
                  <span className="text-[9px] font-black text-white/30 uppercase italic font-mono mr-1">Start:</span>
                  <input
                    type="date"
                    value={pnlRangeStart}
                    onChange={(e) => setPnlRangeStart(e.target.value)}
                    className="bg-transparent text-white font-mono text-[10px] focus:outline-none"
                  />
                </div>
                <div className="flex items-center gap-1 bg-white/[0.02] border border-white/5 rounded-lg px-2 py-1">
                  <span className="text-[9px] font-black text-white/30 uppercase italic font-mono mr-1">End:</span>
                  <input
                    type="date"
                    value={pnlRangeEnd}
                    onChange={(e) => setPnlRangeEnd(e.target.value)}
                    className="bg-transparent text-white font-mono text-[10px] focus:outline-none"
                  />
                </div>
                <button
                  onClick={handleQueryRangePnL}
                  disabled={loadingRangePnL}
                  className="px-3 py-1.5 rounded-lg bg-cyan-neon/10 hover:bg-cyan-neon hover:text-black border border-cyan-neon/20 text-cyan-neon text-[10px] font-black uppercase tracking-wider transition-all italic flex items-center gap-1 disabled:opacity-50"
                >
                  {loadingRangePnL ? <Loader2 className="animate-spin" size={11} /> : "Query Ledger"}
                </button>
              </div>
            </div>

            {rangePnLData && (
              <div className="grid grid-cols-4 gap-4 mt-1 bg-[#0A0A0C]/40 border border-white/5 rounded-xl p-3 text-[10px] font-mono uppercase tracking-wider">
                {/* Start snapshot info */}
                <div className="space-y-1">
                  <span className="text-white/30 block">Start Snapshot</span>
                  <span className="text-white font-black block text-[11px]">
                    {new Date(rangePnLData.start_snapshot.timestamp).toLocaleDateString()}
                  </span>
                  <div className="text-[9px] text-white/50 space-y-0.5 mt-1 font-mono">
                    <div>Cash: {formatCurrency(rangePnLData.start_snapshot.cash_cents)}</div>
                    <div>Margin: {formatCurrency(rangePnLData.start_snapshot.margin_cents)}</div>
                    <div className="font-black text-cyan-neon">Total: {formatCurrency(rangePnLData.start_snapshot.total_cents)}</div>
                  </div>
                </div>

                {/* End snapshot info */}
                <div className="space-y-1">
                  <span className="text-white/30 block">End Snapshot</span>
                  <span className="text-white font-black block text-[11px]">
                    {new Date(rangePnLData.end_snapshot.timestamp).toLocaleDateString()}
                  </span>
                  <div className="text-[9px] text-white/50 space-y-0.5 mt-1 font-mono">
                    <div>Cash: {formatCurrency(rangePnLData.end_snapshot.cash_cents)}</div>
                    <div>Margin: {formatCurrency(rangePnLData.end_snapshot.margin_cents)}</div>
                    <div className="font-black text-cyan-neon">Total: {formatCurrency(rangePnLData.end_snapshot.total_cents)}</div>
                  </div>
                </div>

                {/* Sum of transfers */}
                <div className="space-y-1 flex flex-col justify-center pl-2">
                  <span className="text-white/30 block">Net Transfers</span>
                  <span className="text-white font-black block text-[12px] text-yellow-500 mt-1 font-mono">
                    {rangePnLData.transfers_sum_cents >= 0 ? "+" : ""}{formatCurrency(rangePnLData.transfers_sum_cents)}
                  </span>
                  <span className="text-[8px] text-white/30 mt-1">Deposits - Withdrawals in range</span>
                </div>

                {/* Interval P&L */}
                <div className="space-y-1 flex flex-col justify-center border-l border-white/5 pl-4">
                  <span className="text-white/30 block">Calculated P&L</span>
                  <span className={cn(
                    "text-sm font-black block italic tracking-tight mt-1 font-mono",
                    rangePnLData.pnl_cents >= 0 ? "text-chart-green" : "text-magenta-cyber"
                  )}>
                    {rangePnLData.pnl_cents >= 0 ? "+" : ""}{formatCurrency(rangePnLData.pnl_cents)}
                  </span>
                  <span className="text-[8px] text-white/30 mt-1">True delta, net of transfers</span>
                </div>
              </div>
            )}
          </motion.div>

          {/* Main Workspace - Two columns */}
          <div className="flex-1 grid grid-cols-12 gap-4 min-h-0 overflow-hidden">

            {/* Left Column: P&L Growth Chart */}
            <div className="col-span-12 lg:col-span-8 glass-card border border-white/5 p-4 flex flex-col min-h-0 relative group">
              <div className="flex items-center justify-between mb-3 shrink-0">
                <div>
                  <h3 className="text-[10px] font-black uppercase tracking-[0.3em] text-white/30 mb-0.5 italic font-mono">
                    Performance History
                  </h3>
                  <h2 className="text-sm font-black tracking-tighter uppercase italic text-white flex items-center gap-1.5">
                    Profit over Time
                    <InfoTooltip content="Visual progression of historical profit and loss." />
                  </h2>
                </div>
                <div className="flex items-center gap-2">
                  <div className="flex items-center bg-white/[0.03] border border-white/5 rounded-lg px-2 py-1 text-[10px] font-black uppercase tracking-widest text-white/60">
                    <Calendar size={11} className="mr-1" />
                    Last 30 Days
                  </div>
                </div>
              </div>

              <div className="h-[200px] shrink-0 w-full relative">
                {!mounted || loading ? (
                  <div className="absolute inset-0 flex items-center justify-center">
                    <Loader2 className="animate-spin text-cyan-neon" size={24} />
                  </div>
                ) : (
                  <ResponsiveContainer width="100%" height="100%">
                    <AreaChart data={dailyHistory}>
                      <defs>
                        <linearGradient id="colorPnL" x1="0" y1="0" x2="0" y2="1">
                          <stop offset="5%" stopColor="#00F5FF" stopOpacity={0.2}/>
                          <stop offset="95%" stopColor="#00F5FF" stopOpacity={0}/>
                        </linearGradient>
                      </defs>
                      <CartesianGrid strokeDasharray="3 3" stroke="#ffffff05" vertical={false} />
                      <XAxis 
                        dataKey="date" 
                        stroke="#ffffff20" 
                        fontSize={9} 
                        tickLine={false} 
                        axisLine={false}
                        tickFormatter={(val) => val ? val.split('-').slice(1).join('/') : ''}
                      />
                      <YAxis 
                        stroke="#ffffff20" 
                        fontSize={9} 
                        tickLine={false} 
                        axisLine={false}
                        tickFormatter={(val) => `$${(val/100).toFixed(0)}`}
                      />
                      <Tooltip 
                        contentStyle={{ backgroundColor: '#0A0A0C', border: '1px solid #ffffff10', borderRadius: '8px', fontSize: '9px', fontFamily: 'monospace' }}
                        itemStyle={{ color: '#00F5FF', fontWeight: 'bold' }}
                        labelStyle={{ color: 'rgba(255,255,255,0.4)', fontWeight: 'bold' }}
                        formatter={(value: any) => [`$${(Number(value) / 100).toFixed(2)}`, 'PnL']}
                      />
                      <Area 
                        type="monotone" 
                        dataKey="pnl" 
                        stroke="#00F5FF" 
                        strokeWidth={1.5}
                        fillOpacity={1} 
                        fill="url(#colorPnL)" 
                        animationDuration={1500}
                      />
                    </AreaChart>
                  </ResponsiveContainer>
                )}
              </div>

              {/* Settled Fills of Selected Period */}
              <div className="mt-4 border-t border-white/5 pt-4 flex-1 flex flex-col min-h-0">
                <div className="flex items-center justify-between mb-2 shrink-0">
                  <h3 className="text-[10px] font-black uppercase tracking-[0.2em] text-white/30 italic font-mono">
                    Settled Fills ({filteredTradesForReport.length})
                  </h3>
                </div>
                <div className="flex-1 overflow-y-auto pr-1 min-h-0 scrollbar-thin">
                  {filteredTradesForReport.length === 0 ? (
                    <div className="h-full flex flex-col items-center justify-center text-white/20 gap-1 py-8">
                      <TrendingUp size={16} className="text-white/10" />
                      <span className="text-[9px] font-mono uppercase tracking-widest">No Settled Fills in Period</span>
                    </div>
                  ) : (
                    <table className="w-full text-left border-collapse text-[10px]">
                      <thead>
                        <tr className="border-b border-white/5 text-[8px] font-black uppercase tracking-wider text-white/40 font-mono">
                          <th className="pb-1.5 pl-1">Trade ID</th>
                          <th className="pb-1.5">Sport</th>
                          <th className="pb-1.5">Side</th>
                          <th className="pb-1.5 text-right">Contracts</th>
                          <th className="pb-1.5 text-right">Result</th>
                          <th className="pb-1.5 text-right pl-2">P&L</th>
                        </tr>
                      </thead>
                      <tbody className="divide-y divide-white/[0.02]">
                        {filteredTradesForReport.map((trade) => {
                          const pnl = trade.pnl_cents || 0;
                          const isProfit = pnl >= 0;
                          return (
                            <tr key={trade.quote_id} className="hover:bg-white/[0.01] transition-colors">
                              <td className="py-1.5 font-mono text-[9px] pl-1 text-white/50">
                                #{trade.quote_id.slice(0, 8)}
                              </td>
                              <td className="py-1.5 font-black italic uppercase text-white/80">
                                {trade.sport}
                              </td>
                              <td className="py-1.5">
                                <span className={cn(
                                  "px-1 py-0.5 rounded text-[8px] font-mono font-black italic tracking-wide",
                                  trade.accepted_side.toUpperCase() === "YES"
                                    ? "bg-chart-green/10 text-chart-green border border-chart-green/20"
                                    : "bg-magenta-cyber/10 text-magenta-cyber border border-magenta-cyber/20"
                                )}>
                                  {trade.accepted_side.toUpperCase()}
                                </span>
                              </td>
                              <td className="py-1.5 text-right font-mono text-white/60">
                                {trade.contracts_fp.toFixed(1)}
                              </td>
                              <td className="py-1.5 text-right font-mono uppercase text-white/50 text-[9px]">
                                {trade.market_result || "---"}
                              </td>
                              <td className={cn(
                                "py-1.5 text-right font-black font-mono pl-2",
                                isProfit ? "text-chart-green" : "text-magenta-cyber"
                              )}>
                                {isProfit ? "+" : ""}{(pnl / 100).toFixed(2)}$
                              </td>
                            </tr>
                          );
                        })}
                      </tbody>
                    </table>
                  )}
                </div>
              </div>
            </div>

            {/* Right Column: Time-Based Performance Report */}
            <div className="col-span-12 lg:col-span-4 glass-card border border-white/5 p-4 flex flex-col min-h-0 relative">
              <div className="flex items-center justify-between mb-3 shrink-0">
                <div>
                  <h3 className="text-[10px] font-black uppercase tracking-[0.3em] text-white/30 mb-0.5 italic font-mono">
                    Analytics Intel
                  </h3>
                  <h2 className="text-sm font-black tracking-tighter uppercase italic text-white flex items-center gap-1.5">
                    Bot Performance Report
                    <InfoTooltip content="Time-based metrics and performance breakdowns for the selected period." />
                  </h2>
                </div>
              </div>

              {/* Period Select Tabs */}
              <div className="flex bg-white/[0.02] border border-white/5 p-0.5 rounded-lg mb-4 shrink-0 font-mono text-[9px]">
                {(["all", "today", "7d", "30d"] as const).map((period) => (
                  <button
                    key={period}
                    onClick={() => setReportPeriod(period)}
                    className={cn(
                      "flex-1 py-1 px-1.5 rounded-md font-black uppercase tracking-wider transition-all",
                      reportPeriod === period
                        ? "bg-cyan-neon/10 text-cyan-neon border border-cyan-neon/20 shadow-[0_0_10px_rgba(0,245,255,0.05)]"
                        : "text-white/40 hover:text-white/80 border border-transparent"
                    )}
                  >
                    {period === "all" ? "All Time" : period === "today" ? "Today" : period === "7d" ? "7 Days" : "30 Days"}
                  </button>
                ))}
              </div>

              {/* Metrics Report List */}
              <div className="flex-1 overflow-y-auto pr-1 space-y-3.5 scrollbar-thin text-xs">
                {/* Metric Item: Net P&L */}
                <div className="bg-white/[0.01] border border-white/[0.03] rounded-lg p-2.5 flex items-center justify-between hover:bg-white/[0.02] transition-colors">
                  <div>
                    <p className="text-[9px] font-mono uppercase tracking-wider text-white/30">Net Profit / Loss</p>
                    <p className={cn(
                      "text-base font-black italic tracking-tight mt-0.5",
                      reportMetrics.totalPnLCents >= 0 ? "text-chart-green" : "text-magenta-cyber"
                    )}>
                      {formatCurrency(reportMetrics.totalPnLCents)}
                    </p>
                  </div>
                  <div className={cn(
                    "p-1.5 rounded-md bg-white/[0.02] border border-white/5 text-[10px] font-mono font-black tracking-widest",
                    reportMetrics.totalPnLCents >= 0 ? "text-chart-green/80 bg-green-500/5" : "text-magenta-cyber/80 bg-magenta-500/5"
                  )}>
                    {reportMetrics.totalPnLCents >= 0 ? "SURPLUS" : "DEFICIT"}
                  </div>
                </div>

                {/* Grid for Volume and winrate */}
                <div className="grid grid-cols-2 gap-3">
                  <div className="bg-white/[0.01] border border-white/[0.03] rounded-lg p-2.5">
                    <p className="text-[9px] font-mono uppercase tracking-wider text-white/30">Trading Volume</p>
                    <p className="text-sm font-black italic text-cyan-neon mt-0.5">
                      {formatCurrency(reportMetrics.totalVolumeCents)}
                    </p>
                  </div>
                  <div className="bg-white/[0.01] border border-white/[0.03] rounded-lg p-2.5">
                    <p className="text-[9px] font-mono uppercase tracking-wider text-white/30">Win Rate</p>
                    <p className="text-sm font-black italic text-chart-green mt-0.5">
                      {reportMetrics.winRate.toFixed(1)}%
                    </p>
                  </div>
                </div>

                {/* Grid for Gross Profit and Gross Loss */}
                <div className="grid grid-cols-2 gap-3">
                  <div className="bg-white/[0.01] border border-white/[0.03] rounded-lg p-2.5">
                    <p className="text-[9px] font-mono uppercase tracking-wider text-white/30">Gross Profit</p>
                    <p className="text-sm font-black italic text-chart-green mt-0.5">
                      {formatCurrency(reportMetrics.grossProfitCents)}
                    </p>
                  </div>
                  <div className="bg-white/[0.01] border border-white/[0.03] rounded-lg p-2.5">
                    <p className="text-[9px] font-mono uppercase tracking-wider text-white/30">Gross Loss</p>
                    <p className="text-sm font-black italic text-magenta-cyber mt-0.5">
                      {formatCurrency(reportMetrics.grossLossCents)}
                    </p>
                  </div>
                </div>

                {/* Progress bar visual for win rate */}
                <div className="px-1">
                  <div className="flex justify-between text-[8px] font-mono uppercase tracking-widest text-white/40 mb-1">
                    <span>Win Edge Ratio</span>
                    <span>{reportMetrics.winRate.toFixed(0)}%</span>
                  </div>
                  <div className="h-1 bg-white/5 rounded-full overflow-hidden">
                    <div 
                      className="h-full bg-gradient-to-r from-chart-green/50 to-chart-green rounded-full transition-all duration-500" 
                      style={{ width: `${reportMetrics.winRate}%` }} 
                    />
                  </div>
                </div>

                {/* Stats Table Section */}
                <div className="border-t border-white/5 pt-3.5 space-y-2 text-[10px] font-mono">
                  <div className="flex justify-between items-center py-1 border-b border-white/[0.02]">
                    <span className="text-white/40 uppercase tracking-wider">Quoted RFQs</span>
                    <span className="text-cyan-neon font-black">{quotedCount} quotes</span>
                  </div>
                  <div className="flex justify-between items-center py-1 border-b border-white/[0.02]">
                    <span className="text-white/40 uppercase tracking-wider">Settled Fills</span>
                    <span className="text-white/80 font-black">{reportMetrics.total} trades</span>
                  </div>
                  <div className="flex justify-between items-center py-1 border-b border-white/[0.02]">
                    <span className="text-white/40 uppercase tracking-wider">Outcome Mix</span>
                    <span className="text-white/80 font-black">
                      <span className="text-chart-green">{reportMetrics.profitCount} W</span>
                      <span className="text-white/20 mx-1">/</span>
                      <span className="text-magenta-cyber">{reportMetrics.lossCount} L</span>
                    </span>
                  </div>
                  <div className="flex justify-between items-center py-1 border-b border-white/[0.02]">
                    <span className="text-white/40 uppercase tracking-wider">Profit Factor</span>
                    <span className={cn(
                      "font-black px-1.5 py-0.5 rounded text-[8px]",
                      reportMetrics.profitFactor >= 2.0 ? "text-cyan-neon bg-cyan-neon/10" :
                      reportMetrics.profitFactor >= 1.1 ? "text-chart-green bg-chart-green/10" :
                      reportMetrics.profitFactor >= 1.0 ? "text-white bg-white/10" :
                      "text-magenta-cyber bg-magenta-cyber/10"
                    )}>
                      {reportMetrics.profitFactor === 99.9 ? "∞" : reportMetrics.profitFactor.toFixed(2)}
                    </span>
                  </div>
                  <div className="flex justify-between items-center py-1 border-b border-white/[0.02]">
                    <span className="text-white/40 uppercase tracking-wider">Return on Trade</span>
                    <span className={cn("font-black", reportMetrics.returnOnTrade >= 0 ? "text-chart-green" : "text-magenta-cyber")}>
                      {reportMetrics.returnOnTrade.toFixed(2)}%
                    </span>
                  </div>
                  <div className="flex justify-between items-center py-1 border-b border-white/[0.02]">
                    <span className="text-white/40 uppercase tracking-wider">Largest Win</span>
                    <span className="text-chart-green font-black">{formatCurrency(reportMetrics.maxWinCents)}</span>
                  </div>
                  <div className="flex justify-between items-center py-1">
                    <span className="text-white/40 uppercase tracking-wider">Largest Loss</span>
                    <span className="text-magenta-cyber font-black">{formatCurrency(reportMetrics.maxLossCents)}</span>
                  </div>
                </div>
              </div>
            </div>

          </div>
        </div>
      </main>
    </div>
  );
}

function SummaryCard({ label, value, icon: Icon, color, status, tooltip }: any) {
  const isGreen = color === 'green';
  const isMagenta = color === 'magenta';
  const isCyan = color === 'cyan';

  return (
    <motion.div 
      initial={{ opacity: 0, y: 10 }}
      animate={{ opacity: 1, y: 0 }}
      className="glass-card p-3 rounded-xl border border-white/5 relative group hover:border-cyan-neon/10 transition-all flex flex-col justify-between"
    >
      <div className="flex items-center justify-between mb-1">
        <span className="text-white/30 text-[10px] font-black uppercase tracking-widest italic font-mono flex items-center">
          <span className="truncate">{label}</span>
          {tooltip && <InfoTooltip content={tooltip} />}
        </span>
        <div className={cn(
          "p-1 rounded bg-white/[0.03] border border-white/5",
          isGreen && "text-chart-green border-chart-green/10",
          isMagenta && "text-magenta-cyber border-magenta-cyber/10",
          isCyan && "text-cyan-neon border-cyan-neon/10"
        )}>
          <Icon size={13} />
        </div>
      </div>
      <div className="flex items-baseline justify-between gap-1 mt-1">
        <p className={cn(
          "text-sm font-black tracking-tight italic",
          isGreen && "text-chart-green",
          isMagenta && "text-magenta-cyber",
          isCyan && "text-cyan-neon"
        )}>
          {value}
        </p>
        <span className="text-[9px] font-mono text-white/40 tracking-wider uppercase">
          {status}
        </span>
      </div>
    </motion.div>
  );
}


