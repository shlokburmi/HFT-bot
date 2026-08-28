"use client";

import { motion } from "framer-motion";
import { 
  Zap, 
  Signal, 
  Activity, 
  Settings, 
  Bell, 
  ShieldCheck, 
  Clock, 
  RefreshCw, 
  AlertTriangle, 
  Server, 
  Target, 
  ShieldAlert 
} from "lucide-react";
import { cn } from "@/lib/utils";

export function DashboardHeader({ 
  title, 
  latency = "...", 
  status = "OPERATIONAL",
  balance = null,
  uptime = null,
  throughput = null,
  queuePressure = null,
  memory = null,
  tickers = null,
  isHalted = false,
  isBotConnected = false,
  onHaltToggle
}: { 
  title: string;
  latency?: string | number | null;
  status?: string;
  balance?: number | null;
  uptime?: number | null;
  throughput?: number | null;
  queuePressure?: number | null;
  memory?: number | null;
  tickers?: number | null;
  isHalted?: boolean;
  isBotConnected?: boolean;
  onHaltToggle?: () => void;
}) {
  const formatUptime = (seconds: number) => {
    const hrs = Math.floor(seconds / 3600);
    const mins = Math.floor((seconds % 3600) / 60);
    const secs = seconds % 60;
    return `${hrs}h ${mins}m ${secs}s`;
  };

  return (
    <header className="h-16 glass-card sticky top-0 border-b border-white/5 flex items-center justify-between px-6 z-40 bg-background/50 backdrop-blur-3xl shrink-0 gap-4">
      {/* Title & Status */}
      <motion.div 
        initial={{ opacity: 0, x: -10 }} 
        animate={{ opacity: 1, x: 0 }} 
        className="flex items-center gap-4 min-w-0 flex-1"
      >
        <h1 className="text-base font-black tracking-tighter uppercase text-white truncate shrink-0 max-w-[150px] lg:max-w-none">
          {title}
        </h1>
        
        <div className="h-4 w-px bg-white/5 shrink-0" />

        {/* Status Pills */}
        <div className="flex items-center gap-2 overflow-hidden shrink-0">
          <div className={cn(
            "flex items-center gap-2 px-3 py-1 border rounded-lg transition-all duration-500 ease-out backdrop-blur-md",
            status === "DISCONNECTED" 
              ? "bg-indigo-pulse/10 border-indigo-pulse/30 shadow-[0_0_12px_rgba(99,102,241,0.15)]" 
              : "bg-cyan-neon/10 border-cyan-neon/30 shadow-[0_0_12px_rgba(0,240,255,0.15)]"
          )}>
            <div className={cn(
              "w-1.5 h-1.5 rounded-full transition-all duration-500",
              status === "DISCONNECTED" 
                ? "bg-indigo-pulse animate-pulse shadow-[0_0_8px_rgba(99,102,241,0.8)]" 
                : "bg-cyan-neon animate-pulse shadow-[0_0_8px_rgba(0,240,255,0.8)]"
            )} />
            <span className={cn(
              "text-[9px] font-black uppercase tracking-widest leading-none whitespace-nowrap transition-colors duration-500", 
              status === "DISCONNECTED" ? "text-indigo-pulse" : "text-cyan-neon"
            )}>
              {status === "DISCONNECTED" ? "Connection: Disconnected" : "Connection: Active"}
            </span>
            <div className="h-2 w-[1px] bg-white/10 mx-0.5" />
            <span className={cn(
              "text-[9px] font-mono uppercase tracking-widest leading-none transition-colors duration-500", 
              status === "DISCONNECTED" ? "text-indigo-pulse/60" : "text-cyan-neon/60"
            )}>
              {status === "DISCONNECTED" ? "---" : `${latency}ms`}
            </span>
          </div>
          
          <div className="flex items-center gap-2 px-3 py-1 bg-cyan-neon/5 border border-cyan-neon/10 rounded-lg transition-all duration-300">
            <ShieldCheck className="text-cyan-neon animate-pulse" size={10} />
            <span className="text-[9px] font-black text-cyan-neon uppercase tracking-widest leading-none whitespace-nowrap">Funds:</span>
            <span className="text-[11px] font-bold text-white tracking-tight ml-1 font-mono">
              {balance === null || balance === undefined ? "---" : `$${(balance / 100).toLocaleString(undefined, { minimumFractionDigits: 2 })}`}
            </span>
          </div>

          <div className={cn(
            "flex items-center gap-2 px-3 py-1 border rounded-lg transition-all duration-500 ease-out",
            status === "DISCONNECTED" 
              ? "bg-indigo-pulse/5 border-indigo-pulse/10" 
              : status === "SUSPENDED"
                ? "bg-amber-500/5 border-amber-500/20"
                : "bg-emerald/5 border-emerald/20"
          )}>
            <Activity className={cn(
              "transition-colors duration-500",
              status === "DISCONNECTED" 
                ? "text-indigo-pulse" 
                : status === "SUSPENDED"
                  ? "text-amber-500 animate-pulse"
                  : "text-emerald animate-pulse"
            )} size={10} />
            <span className={cn(
              "text-[9px] font-black uppercase tracking-widest leading-none outline-none whitespace-nowrap transition-colors duration-500",
              status === "DISCONNECTED" 
                ? "text-indigo-pulse" 
                : status === "SUSPENDED"
                  ? "text-amber-500"
                  : "text-emerald"
            )}>
              Engine: {status}
            </span>
          </div>
        </div>

        {/* Live Header Metrics (Hidden on small screens) */}
        {isBotConnected && (
          <div className="hidden xl:flex items-center gap-4 border-l border-white/5 pl-4 overflow-hidden shrink-0">
            {uptime !== null && (
              <div className="flex items-center gap-1.5 text-[10px] font-mono uppercase tracking-wider">
                <Clock size={11} className={cn("shrink-0", isHalted ? "text-indigo-pulse" : "text-emerald")} />
                <span className="text-white/30">Uptime:</span>
                <span className="text-white font-bold">{formatUptime(uptime)}</span>
              </div>
            )}
            {throughput !== null && (
              <div className="flex items-center gap-1.5 text-[10px] font-mono uppercase tracking-wider">
                <RefreshCw size={11} className="text-white/40 shrink-0" />
                <span className="text-white/30">Speed:</span>
                <span className="text-white font-bold">{throughput}/MIN</span>
              </div>
            )}
            {queuePressure !== null && (
              <div className="flex items-center gap-1.5 text-[10px] font-mono uppercase tracking-wider">
                <AlertTriangle size={11} className={cn("shrink-0", queuePressure > 5 ? "text-indigo-pulse" : "text-white/40")} />
                <span className="text-white/30">Queue:</span>
                <span className={cn("font-bold", queuePressure > 5 ? "text-indigo-pulse" : "text-white")}>{queuePressure} PEND</span>
              </div>
            )}
            {memory !== null && (
              <div className="flex items-center gap-1.5 text-[10px] font-mono uppercase tracking-wider">
                <Server size={11} className="text-white/40 shrink-0" />
                <span className="text-white/30">Memory:</span>
                <span className="text-white font-bold">{memory} MB</span>
              </div>
            )}
            {tickers !== null && (
              <div className="flex items-center gap-1.5 text-[10px] font-mono uppercase tracking-wider">
                <Target size={11} className="text-cyan-neon shrink-0" />
                <span className="text-white/30">Ticker:</span>
                <span className="text-cyan-neon font-bold">{tickers} TCKS</span>
              </div>
            )}
          </div>
        )}
      </motion.div>

      {/* Controls */}
      <div className="flex items-center gap-4 shrink-0">
        {/* Icons */}
        <div className="flex items-center gap-0.5">
          <button className="w-9 h-9 flex items-center justify-center text-white/20 hover:text-cyan-neon hover:bg-cyan-neon/5 rounded-xl transition-all">
            <Bell size={16} />
          </button>
          <button className="w-9 h-9 flex items-center justify-center text-white/20 hover:text-cyan-neon hover:bg-cyan-neon/5 rounded-xl transition-all">
            <Settings size={16} />
          </button>
        </div>
      </div>
    </header>
  );
}
