"use client";

import { motion, AnimatePresence } from "framer-motion";
import {
  Activity,
  TrendingUp,
  Zap,
  Server,
  ShieldCheck,
  ShieldAlert,
  ArrowRight,
  Target,
  BarChart3,
  Clock,
  AlertTriangle,
  FileCheck,
  History,
  Dices,
  Save,
  RotateCcw,
  Ban,
  RefreshCw,
  Lock,
  ArrowUpRight,
  Download,
  Filter,
  Loader2,
  Search,
  ChevronLeft,
  ChevronRight,
  CheckCircle2,
  XCircle,
  Copy,
  Check,
  Info,
} from "lucide-react";
import { cn } from "@/lib/utils";
import { Sidebar } from "@/app/components/Sidebar";
import { DashboardHeader } from "@/app/components/DashboardHeader";
import { useState, useEffect, useCallback, Suspense, useMemo } from "react";
import { useSearchParams, useRouter } from "next/navigation";

// --- Types ---
interface BotStats {
  status: string;
  uptime_seconds: number;
  realized_pnl_cents: number;
  circuit_breakers: {
    global_halt: boolean;
    throttled_sports: string[];
  };
  capacity: {
    open_rfq_count: number;
    max_allowed: number;
  };
  exposure_cents: {
    daily_total: number;
    nfl: number;
    nba: number;
    mlb: number;
  };
  pending_exposure_cents: {
    daily_total: number;
    [key: string]: number;
  };
  trackers: Record<string, number>;
  safety: {
    error_count: number;
    last_error_time: string;
    ws_latency_ms: number;
  };
  postgres: string;
  memory_mb: number;
  external_balance_cents: number;
}

interface DecisionLog {
  rfq_id: string;
  sport: string;
  leg_count: number;
  quoted: boolean;
  skip_reason: string;
  quote_id: string | null;
  yes: number | null;
  no: number | null;
  latency: number | null;
  received_at?: string;
}

interface AuditLog {
  quote_id: string;
  quote_req_id: string;
  sport: string;
  contracts_fp: number;
  accepted_side: string;
  cost_cents: number;
  max_payout_cents: number;
  confirmed_at: string;
  legs?: any[];
}

interface AcceptEvent {
  quote_id: string;
  quote_req_id: string;
  sport: string;
  accepted_side: string;
  contracts_fp: number | null;
  is_hvm: boolean;
  status: "accepted" | "confirmed" | "confirm_failed";
  fail_reason: string | null;
  accepted_at: string;
  confirmed_at: string | null;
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
  market_ticker?: string | null;
  latency_ms?: number | string | null;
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

export default function UnifiedDashboard() {
  return (
    <Suspense
      fallback={
        <div className="min-h-screen bg-[#08080A] flex items-center justify-center">
          <Loader2 className="text-cyan-neon animate-spin" size={48} />
        </div>
      }
    >
      <UnifiedDashboardInner />
    </Suspense>
  );
}

interface ConfigFieldProps {
  label: string;
  configKey: string;
  value: string;
  isCurrency?: boolean;
  isPercentage?: boolean;
  onSave: (key: string, value: string) => Promise<void>;
  themeColor: "cyan" | "magenta";
}

function ConfigField({ label, configKey, value, isCurrency, isPercentage, onSave, themeColor }: ConfigFieldProps) {
  const toDisplay = useCallback((raw: string) => {
    if (isCurrency) {
      const cents = parseInt(raw || "0", 10);
      return String(Math.round(cents / 100));
    }
    return raw || "0";
  }, [isCurrency]);

  const toRaw = useCallback((display: string) => {
    if (isCurrency) {
      const dollars = parseFloat(display || "0");
      return String(Math.round(dollars * 100));
    }
    return display || "0";
  }, [isCurrency]);

  const [inputValue, setInputValue] = useState("");
  const [isDirty, setIsDirty] = useState(false);

  useEffect(() => {
    setInputValue(toDisplay(value));
    setIsDirty(false);
  }, [value, toDisplay]);

  const handleDecrement = () => {
    const val = parseInt(inputValue || "0", 10);
    const newVal = val - 1;
    setInputValue(String(newVal));
    setIsDirty(true);
  };

  const handleIncrement = () => {
    const val = parseInt(inputValue || "0", 10);
    const newVal = val + 1;
    setInputValue(String(newVal));
    setIsDirty(true);
  };

  const handleSave = async () => {
    await onSave(configKey, toRaw(inputValue));
    setIsDirty(false);
  };

  return (
    <div className="bg-white/[0.02] border border-white/5 rounded-xl px-2.5 py-1.5 hover:border-white/10 transition-all group flex flex-col justify-between h-full">
      <div className="flex justify-between items-center shrink-0">
        <h3 className="text-[9px] font-black uppercase text-white/80 italic tracking-widest group-hover:text-white transition-colors">
          {label}
        </h3>
        <span className={`text-xs font-black font-mono italic ${themeColor === "cyan" ? "text-cyan-neon" : "text-magenta-cyber"}`}>
          {isCurrency ? `$${inputValue}` : isPercentage ? `${inputValue}%` : `${inputValue}¢`}
        </span>
      </div>

      <div className="flex items-center gap-1.5 mt-1.5 shrink-0">
        <button
          type="button"
          onClick={handleDecrement}
          className="p-1 rounded bg-white/5 hover:bg-white/10 text-white/60 hover:text-white border border-white/5 focus:outline-none transition-all cursor-pointer"
        >
          <ChevronLeft size={10} />
        </button>

        <input
          type="number"
          value={inputValue}
          onChange={(e) => {
            setInputValue(e.target.value);
            setIsDirty(true);
          }}
          className={`w-full bg-white/5 border ${isDirty ? (themeColor === "cyan" ? "border-cyan-neon/40" : "border-magenta-cyber/40") : "border-white/10"} rounded py-0.5 text-[10px] font-mono text-white text-center focus:outline-none [appearance:textfield] [&::-webkit-outer-spin-button]:appearance-none [&::-webkit-inner-spin-button]:appearance-none`}
        />

        <button
          type="button"
          onClick={handleIncrement}
          className="p-1 rounded bg-white/5 hover:bg-white/10 text-white/60 hover:text-white border border-white/5 focus:outline-none transition-all cursor-pointer"
        >
          <ChevronRight size={10} />
        </button>
      </div>

      <div className="h-4 mt-1.5 shrink-0">
        {isDirty && (
          <button
            type="button"
            onClick={handleSave}
            className={`w-full text-[8px] font-black uppercase tracking-widest py-0.5 rounded text-center transition-all cursor-pointer ${themeColor === "cyan"
              ? "bg-cyan-neon/10 text-cyan-neon border border-cyan-neon/20 hover:bg-cyan-neon/20"
              : "bg-magenta-cyber/10 text-magenta-cyber border border-magenta-cyber/20 hover:bg-magenta-cyber/20"
              }`}
          >
            Update
          </button>
        )}
      </div>
    </div>
  );
}

const getAmericanOdds = (probStr: string) => {
  const p = parseFloat(probStr);
  if (isNaN(p) || p <= 0 || p >= 100) return "";
  if (p === 50) return "+100";
  if (p > 50) {
    const odds = Math.round(-(p / (100 - p)) * 100);
    return `${odds}`;
  } else {
    const odds = Math.round(((100 - p) / p) * 100);
    return `+${odds}`;
  }
};

const parseTickerToBet = (ticker: string): string => {
  if (!ticker) return "Unknown Bet";
  
  const parts = ticker.split('-');
  if (parts.length < 2) return ticker;

  const prefix = parts[0];
  const target = parts.slice(2).join('-');

  // 1. Crypto Markets (15M / Daily)
  if (prefix.startsWith("KXBTC") || prefix.startsWith("KXETH") || prefix.startsWith("KXSOL") || prefix.startsWith("KXXRP") || prefix.startsWith("KXSOLD") || prefix.startsWith("KXXRPD")) {
    let coinName = "Crypto";
    if (prefix.includes("BTC")) coinName = "Bitcoin";
    else if (prefix.includes("ETH")) coinName = "Ethereum";
    else if (prefix.includes("SOL")) coinName = "Solana";
    else if (prefix.includes("XRP")) coinName = "XRP";

    const is15M = prefix.includes("15M");
    const intervalStr = is15M ? "15m" : "Daily";

    if (target.startsWith("T")) {
      const priceVal = target.substring(1);
      return `${coinName} ${intervalStr} Price: Target $${priceVal}`;
    }
    return `${coinName} ${intervalStr} Price (Bracket: ${target})`;
  }

  // 2. Tennis (ATP Challenger Match)
  if (prefix.includes("ATPCHALLENGER")) {
    const matchupPart = parts[1] || "";
    const match = matchupPart.match(/[A-Z]{6,}$/);
    const teamCode = match ? match[0] : "";
    let playerA = "Player A", playerB = "Player B";
    if (teamCode.length === 6) {
      playerA = teamCode.substring(0, 3);
      playerB = teamCode.substring(3);
    }
    
    const teamNames: Record<string, string> = {
      "DIN": "Dino", "BLA": "Blanch", "VAS": "Vasa", "DHA": "Damm",
      "RIB": "Riba", "MCD": "McDonald", "BER": "Bergs", "FOM": "Fomina",
      "ALC": "Alcaraz", "GUI": "Guinard", "PAP": "Pappas"
    };
    const getPlayerName = (code: string) => teamNames[code] || code;

    return `${getPlayerName(target)} ML`;
  }

  // 3. Multi-Game Extended / Legacy Empty Legs
  if (prefix.includes("MVESPORTSMULTIGAMEEXTENDED")) {
    return "Multi-Game Parlay Envelope";
  }

  // Extract matchup part
  const matchupPart = parts[1] || "";
  const match = matchupPart.match(/[A-Z]{6,}$/);
  const teamCode = match ? match[0] : "";
  
  let teamA = "Team A", teamB = "Team B";
  if (teamCode.length === 6) {
    teamA = teamCode.substring(0, 3);
    teamB = teamCode.substring(3);
  } else if (teamCode.length === 8) {
    teamA = teamCode.substring(0, 4);
    teamB = teamCode.substring(4);
  }

  const teamNames: Record<string, string> = {
    // Soccer Countries
    "POR": "Portugal", "COD": "Congo DR", "FRA": "France", "IRQ": "Iraq",
    "NOR": "Norway", "SEN": "Senegal", "USA": "United States", "MEX": "Mexico",
    "ENG": "England", "GER": "Germany", "ESP": "Spain", "ITA": "Italy",
    "ARG": "Argentina", "BRA": "Brazil", "CIV": "Cote d'Ivoire", "TIE": "Draw/Tie",
    "KSA": "Saudi Arabia", "URU": "Uruguay", "IRI": "Iran", "NZL": "New Zealand",
    "BEL": "Belgium", "EGY": "Egypt", "PAN": "Panama", "CRO": "Croatia",
    "UZB": "Uzbekistan", "GHA": "Ghana",
    // MLB Teams (Merged duplicates with WNBA)
    "COL": "Rockies", "CHC": "Cubs", "PIT": "Pirates", "ATH": "Athletics",
    "LAD": "Dodgers", "NYY": "Yankees", "BOS": "Red Sox", "SFG": "Giants",
    "HOU": "Astros", "ATL": "Atlanta", "NYM": "Mets", "PHI": "Phillies",
    "TOR": "Toronto", "BAL": "Orioles", "CLE": "Guardians", "CWS": "White Sox",
    "DET": "Tigers", "KC": "Royals", "MIN": "Twins", "LAA": "Angels",
    "SEA": "Seattle", "TEX": "Rangers", "MIA": "Marlins", "WSH": "Nationals",
    "CIN": "Reds", "MIL": "Brewers", "STL": "Cardinals", "ARI": "Diamondbacks",
    "SDP": "Padres", "OAK": "Athletics", "TB": "Rays", "TBR": "Rays",
    "SD": "Padres", "SF": "Giants",
    // WNBA specific
    "PHX": "Phoenix Mercury", "IND": "Indiana Fever", "DAL": "Dallas Wings"
  };

  const getTeamName = (code: string) => teamNames[code] || code;

  // 4. GAME WINNER / WNBA GAME
  if (prefix.includes("GAME")) {
    if (target === "TIE" || target === "DRAW") {
      return "Tie / Draw";
    }
    return `${getTeamName(target)} ML`;
  }

  // 5. TOTAL GOALS / RUNS
  if (prefix.includes("TOTAL")) {
    const isBaseball = prefix.startsWith("KXMLB");
    const suffix = isBaseball ? "Runs" : "Goals";
    return `Over/Under ${target} ${suffix}`;
  }

  // 6. BOTH TEAMS TO SCORE (BTTS)
  if (prefix.includes("BTTS")) {
    return "Both Teams to Score (BTTS)";
  }

  // 7. SPREAD / HANDICAP
  if (prefix.includes("SPREAD")) {
    const numIdx = target.search(/[0-9]/);
    if (numIdx !== -1) {
      const spreadTeam = target.substring(0, numIdx);
      const spreadValue = target.substring(numIdx);
      const cleanValue = spreadValue.startsWith("-") || spreadValue.startsWith("+") ? spreadValue : `-${spreadValue}`;
      return `${getTeamName(spreadTeam)} ${cleanValue}`;
    }
    return `${target} Spread`;
  }

  // 8. MLB Pitcher Strikeouts (KS)
  if (prefix.includes("MLBKS")) {
    let cleanPlayer = target;
    if (cleanPlayer.startsWith(teamA)) {
      cleanPlayer = cleanPlayer.substring(teamA.length);
    } else if (cleanPlayer.startsWith(teamB)) {
      cleanPlayer = cleanPlayer.substring(teamB.length);
    }
    const partsVal = cleanPlayer.split('-');
    const kTarget = partsVal[partsVal.length - 1];
    let playerPart = partsVal[0] || "";
    playerPart = playerPart.replace(/[\d-]/g, "");
    
    let playerName = playerPart;
    if (playerPart.includes("ZWHEELER")) playerName = "Zack Wheeler";
    else if (playerPart.includes("CBURNS")) playerName = "Corbin Burnes";
    else {
      playerName = playerPart.replace(/([A-Z])/g, ' $1').trim();
    }
    return `${playerName} Over/Under ${kTarget} Ks`;
  }

  // 9. MLB Player Hits (HIT)
  if (prefix.includes("MLBHIT")) {
    let cleanPlayer = target;
    if (cleanPlayer.startsWith(teamA)) {
      cleanPlayer = cleanPlayer.substring(teamA.length);
    } else if (cleanPlayer.startsWith(teamB)) {
      cleanPlayer = cleanPlayer.substring(teamB.length);
    }
    const partsVal = cleanPlayer.split('-');
    const hitTarget = partsVal[partsVal.length - 1];
    let playerPart = partsVal[0] || "";
    playerPart = playerPart.replace(/[\d-]/g, "");

    let playerName = playerPart;
    if (playerPart.includes("SOHTANI")) playerName = "Shohei Ohtani";
    else if (playerPart.includes("KTUCKER")) playerName = "Kyle Tucker";
    else if (playerPart.includes("JCAMINERO")) playerName = "Junior Caminero";
    else if (playerPart.includes("MBETTS")) playerName = "Mookie Betts";
    else if (playerPart.includes("FFREEMAN")) playerName = "Freddie Freeman";
    else if (playerPart.includes("JARANDA")) playerName = "Jonathan Aranda";
    else {
      playerName = playerPart.replace(/([A-Z])/g, ' $1').trim();
    }
    return `${playerName} Over/Under ${hitTarget} Hits`;
  }

  // 10. MLB Player Home Runs (HRR)
  if (prefix.includes("MLBHRR")) {
    let cleanPlayer = target;
    if (cleanPlayer.startsWith(teamA)) {
      cleanPlayer = cleanPlayer.substring(teamA.length);
    } else if (cleanPlayer.startsWith(teamB)) {
      cleanPlayer = cleanPlayer.substring(teamB.length);
    }
    const partsVal = cleanPlayer.split('-');
    const hrTarget = partsVal[partsVal.length - 1];
    let playerPart = partsVal[0] || "";
    playerPart = playerPart.replace(/[\d-]/g, "");

    let playerName = playerPart;
    if (playerPart.includes("YALVAREZ")) playerName = "Yordan Alvarez";
    else if (playerPart.includes("CWALKER")) playerName = "Christian Walker";
    else {
      playerName = playerPart.replace(/([A-Z])/g, ' $1').trim();
    }
    return `${playerName} Over/Under ${hrTarget} HRs`;
  }

  // 11. PLAYER GOALS (PROPS)
  if (prefix.includes("GOAL")) {
    let cleanPlayer = target;
    if (cleanPlayer.startsWith(teamA)) {
      cleanPlayer = cleanPlayer.substring(teamA.length);
    } else if (cleanPlayer.startsWith(teamB)) {
      cleanPlayer = cleanPlayer.substring(teamB.length);
    }
    const partsVal = cleanPlayer.split('-');
    let playerPart = partsVal[0] || "";
    const countVal = partsVal[1] || "";
    playerPart = playerPart.replace(/[\d]/g, "");

    let playerName = playerPart;
    if (playerPart.includes("KMBAPP")) playerName = "Kylian Mbappé";
    else if (playerPart.includes("EHAALA")) playerName = "Erling Haaland";
    else if (playerPart.includes("LMESSI")) playerName = "Lionel Messi";
    else if (playerPart.includes("CRONAL")) playerName = "Cristiano Ronaldo";
    else if (playerPart.includes("HKANE")) playerName = "Harry Kane";
    else if (playerPart.includes("CRIS")) playerName = "Cristiano Ronaldo";
    else {
      playerName = playerPart.replace(/([A-Z])/g, ' $1').trim();
    }

    if (countVal && countVal !== "1") {
      return `${playerName} ${countVal}+ Goals`;
    }
    return `${playerName} to score`;
  }

  return ticker;
};


function UnifiedDashboardInner() {
  const searchParams = useSearchParams();
  const router = useRouter();
  const [activeTab, setActiveTab] = useState(
    searchParams.get("tab") || "overview",
  );
  const [activeSubTab, setActiveSubTab] = useState<"logs" | "audit">("logs");
  const [stats, setStats] = useState<BotStats | null>(null);
  const [isBotConnected, setIsBotConnected] = useState(false);
  const [config, setConfig] = useState<Record<string, string | null>>({});
  const [analyticsData, setAnalyticsData] = useState<any | null>(null);
  const [auditLogs, setAuditLogs] = useState<AuditLog[]>([]);
  const [decisionLogs, setDecisionLogs] = useState<DecisionLog[]>([]);
  const [acceptEvents, setAcceptEvents] = useState<AcceptEvent[]>([]);
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [copiedId, setCopiedId] = useState<string | null>(null);

  // Manual Funding state
  const [fundAmount, setFundAmount] = useState("");
  const [submittingFund, setSubmittingFund] = useState(false);
  const [fundActionType, setFundActionType] = useState<"deposit" | "withdraw" | null>(null);
  const [fundError, setFundError] = useState<string | null>(null);
  const [fundSuccess, setFundSuccess] = useState<string | null>(null);

  const [unsettledTrades, setUnsettledTrades] = useState<UnsettledTrade[]>([]);
  const [settledTrades, setSettledTrades] = useState<UnsettledTrade[]>([]);
  const [selectedTradeId, setSelectedTradeId] = useState<string | null>(null);

  // Auto-select first trade (unsettled or settled) if none selected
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

  const [selectedReceiptId, setSelectedReceiptId] = useState<string | null>(null);
  const [searchTerm, setSearchTerm] = useState("");
  const [filterSide, setFilterSide] = useState<"ALL" | "YES" | "NO">("ALL");
  const [filterActionType, setFilterActionType] = useState<"QUOTED" | "ALL" | "SKIPPED">("QUOTED");

  const filteredLogs = useMemo(() => {
    return auditLogs.filter(log => {
      const matchSearch = log.quote_id.toLowerCase().includes(searchTerm.toLowerCase()) || log.sport.toLowerCase().includes(searchTerm.toLowerCase());
      const matchFilter = filterSide === "ALL" || log.accepted_side === filterSide;
      return matchSearch && matchFilter;
    });
  }, [auditLogs, searchTerm, filterSide]);

  const filteredDecisionLogs = useMemo(() => {
    if (!decisionLogs) return [];
    return decisionLogs.filter(log => {
      if (filterActionType === "QUOTED") return log.quoted;
      if (filterActionType === "SKIPPED") return !log.quoted;
      return true;
    });
  }, [decisionLogs, filterActionType]);

  const confirmFailures = useMemo(() => {
    if (!acceptEvents || !Array.isArray(acceptEvents)) return [];
    return acceptEvents.filter((e) => e.status === "confirm_failed");
  }, [acceptEvents]);

  const formatTime = useCallback((iso: string | null) => {
    if (!iso) return "---";
    return new Date(iso).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: "2-digit" });
  }, []);
  // Config Fetching
  const fetchConfig = useCallback(async () => {
    try {
      const res = await fetch("/api/bot/config");
      if (res.ok) {
        const data = await res.json();
        setConfig(data);
      }
    } catch (err) {
      console.error("Config fetch failed:", err);
    }
  }, []);

  // Audit Logs Fetching
  const fetchAudit = useCallback(async () => {
    try {
      const res = await fetch("/api/bot/audit");
      if (res.ok) {
        const data = await res.json();
        setAuditLogs(data);
      }
    } catch (err) {
      console.error("Audit fetch failed:", err);
    }
  }, []);

  const fetchDecisionLogs = useCallback(async () => {
    try {
      const res = await fetch("/api/bot/logs");
      if (res.ok) {
        const data = await res.json();
        setDecisionLogs(data);
      }
    } catch (err: any) {
      // Silent fail if bot is just disconnected
      if (err?.cause?.code !== "ECONNREFUSED") {
        console.error("Decision logs fetch failed:", err);
      }
    }
  }, []);

  const fetchAcceptEvents = useCallback(async () => {
    try {
      const res = await fetch("/api/bot/accept-events");
      if (res.ok) {
        const data = await res.json();
        setAcceptEvents(data || []);
      }
    } catch (err: any) {
      if (err?.cause?.code !== "ECONNREFUSED") {
        console.error("Accept events fetch failed:", err);
      }
    }
  }, []);

  const fetchAnalytics = useCallback(async () => {
    try {
      const res = await fetch("/api/bot/analytics");
      if (res.ok) {
        const d = await res.json();
        setAnalyticsData(d);
      }
    } catch (err) {
      console.error("Failed to fetch analytics:", err);
    }
  }, []);

  useEffect(() => {
    // Initial fetch of config and accept events (SSE will keep them live)
    fetchConfig();
    fetchAcceptEvents();
    fetchAnalytics();

    // Setup Server-Sent Events
    const eventSource = new EventSource("/api/bot/stream");

    eventSource.addEventListener("stats", (e) => {
      try {
        setStats(JSON.parse(e.data));
        setIsBotConnected(true);
        setLoading(false);
      } catch (err) { }
    });

    eventSource.addEventListener("analytics", (e) => {
      try {
        setAnalyticsData(JSON.parse(e.data));
        setIsBotConnected(true);
      } catch (err) { }
    });

    eventSource.addEventListener("audit", (e) => {
      try {
        setAuditLogs(JSON.parse(e.data));
        setIsBotConnected(true);
      } catch (err) { }
    });

    eventSource.addEventListener("logs", (e) => {
      try {
        setDecisionLogs(JSON.parse(e.data));
        setIsBotConnected(true);
      } catch (err) { }
    });

    eventSource.addEventListener("accepts", (e) => {
      try {
        const parsed = JSON.parse(e.data);
        setAcceptEvents(parsed || []);
        setIsBotConnected(true);
      } catch (err) { }
    });

    eventSource.addEventListener("unsettled", (e) => {
      try {
        const parsedUnsettled = JSON.parse(e.data);
        setUnsettledTrades(parsedUnsettled || []);
        setIsBotConnected(true);
      } catch (err) { }
    });

    eventSource.addEventListener("settled", (e) => {
      try {
        const parsedSettled = JSON.parse(e.data);
        setSettledTrades(parsedSettled || []);
        setIsBotConnected(true);
      } catch (err) { }
    });

    eventSource.onerror = (err) => {
      setIsBotConnected(false);
      setStats(null); // Phase 1: Explicitly wipe stale data so UI shows offline/missing status
    };

    return () => eventSource.close();
  }, [fetchConfig, fetchAcceptEvents]);

  useEffect(() => {
    const tab = searchParams.get("tab");
    setActiveTab(tab || "overview");

    if (tab === "audit") {
      setActiveSubTab("audit");
    } else {
      setActiveSubTab("logs");
    }
  }, [searchParams]);

  const handleTabChange = (tab: string) => {
    setActiveTab(tab);
    router.push(`/dashboard?tab=${tab}`);
  };

  const handleSaveConfig = async (key: string, value: string) => {
    setSaving(true);
    try {
      const res = await fetch("/api/bot/config", {
        method: "POST",
        body: JSON.stringify({ key, value }),
      });
      if (res.ok) {
        fetchConfig(); // Refresh
      }
    } catch (err) {
      console.error("Save failed:", err);
    } finally {
      setSaving(false);
    }
  };

  const handleFundingAction = async (type: "deposit" | "withdraw") => {
    if (!fundAmount || submittingFund) return;
    setSubmittingFund(true);
    setFundActionType(type);
    setFundError(null);
    setFundSuccess(null);

    const cents = Math.round(parseFloat(fundAmount) * 100);
    if (isNaN(cents) || cents <= 0) {
      setFundError("Invalid amount");
      setSubmittingFund(false);
      return;
    }

    try {
      const endpoint = type === "deposit" ? "/api/bot/transfers/deposit" : "/api/bot/transfers/withdraw";
      const res = await fetch(endpoint, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ amount_cents: cents }),
      });
      const data = await res.json();
      if (!res.ok) {
        setFundError(data.message || data.error || "Transfer failed");
      } else {
        setFundSuccess(data.message || "Success!");
        setFundAmount("");
      }
    } catch (err) {
      setFundError("Connection failed");
    } finally {
      setSubmittingFund(false);
      setFundActionType(null);
    }
  };


  const formatUptime = (seconds: number) => {
    const hrs = Math.floor(seconds / 3600);
    const mins = Math.floor((seconds % 3600) / 60);
    const secs = seconds % 60;
    return `${hrs}h ${mins}m ${secs}s`;
  };

  const formatCurrency = (cents: number) => {
    return new Intl.NumberFormat("en-US", {
      style: "currency",
      currency: "USD",
    }).format(cents / 100);
  };

  // derived metrics
  const pnl = stats?.realized_pnl_cents || 0;
  const totalExp = stats?.exposure_cents.daily_total || 0;
  const rfqCount = stats?.capacity.open_rfq_count || 0;
  const uptime = stats?.uptime_seconds || 0;
  const isHalted = stats?.circuit_breakers.global_halt || false;

  const COMBINED_HUD = [
    {
      label: "Net Profit/Loss",
      value: stats ? formatCurrency(pnl) : "---",
      color: !isBotConnected
        ? "text-white/20"
        : pnl >= 0
          ? "text-chart-green"
          : "text-magenta-cyber",
      icon: TrendingUp,
      status: !isBotConnected ? "OFFLINE" : pnl >= 0 ? "PROFIT" : "LOSS",
      tooltip: "Cumulative net profits or losses realized from settled contracts.",
    },
    {
      label: "At-Risk Amount",
      value: stats ? formatCurrency(totalExp) : "---",
      color: !isBotConnected ? "text-white/20" : "text-cyan-neon",
      icon: Target,
      status: !isBotConnected ? "OFFLINE" : "OF $80",
      tooltip: "Current active capital exposed to risk across all open positions.",
    },
    {
      label: "Active Requests",
      value: stats ? rfqCount.toString() : "---",
      color: !isBotConnected ? "text-white/20" : "text-cyan-neon",
      icon: Activity,
      status: !isBotConnected ? "OFFLINE" : "STABLE",
      tooltip: "Current number of active RFQs being processed by the bot.",
    },
    {
      label: "Quoted RFQs",
      value: analyticsData?.summary?.quoted_rfqs_count !== undefined ? analyticsData.summary.quoted_rfqs_count.toString() : "---",
      color: !isBotConnected ? "text-white/20" : "text-cyan-neon",
      icon: Activity,
      status: !isBotConnected ? "OFFLINE" : "PLATFORM OUT",
      tooltip: "Total number of request-for-quotes received and priced.",
    },
    {
      label: "Total Quotes Accepted",
      value: analyticsData?.summary
        ? ((analyticsData.summary.settled_fills_count ?? 0) + (analyticsData.summary.unsettled_fills_count ?? 0)).toString()
        : "---",
      color: !isBotConnected ? "text-white/20" : "text-chart-green",
      icon: Target,
      status: !isBotConnected ? "OFFLINE" : "TOTAL FILLS",
      tooltip: "Total number of quotes accepted by clients (both active and settled).",
    },
  ];

  return (
    <div className="flex bg-[#08080A] text-foreground h-screen overflow-hidden font-display">
      <Sidebar />

      <main className="flex-1 flex flex-col h-screen overflow-hidden">
        <DashboardHeader
          title="Bot Command Center"
          latency={
            stats ? stats.safety.ws_latency_ms?.toFixed(1) || "..." : null
          }
          status={
            !isBotConnected
              ? "DISCONNECTED"
              : isHalted
                ? "SUSPENDED"
                : "OPERATIONAL"
          }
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
          {/* Global Combined Bot KPI HUD */}
          <div className="grid grid-cols-6 gap-4" id="overview">
            {COMBINED_HUD.map((stat, i) => (
              <motion.div
                key={stat.label}
                initial={{ opacity: 0, y: 10 }}
                animate={{ opacity: 1, y: 0 }}
                transition={{ delay: i * 0.03 }}
                className="glass-card p-3 rounded-xl border border-white/5 relative group hover:border-cyan-neon/10 transition-all flex flex-col justify-between"
              >
                <div className="flex items-center justify-between mb-1">
                  <span className="text-white/30 text-[10px] font-black uppercase tracking-widest italic font-mono flex items-center">
                    <span className="truncate">{stat.label}</span>
                    {stat.tooltip && <InfoTooltip content={stat.tooltip} />}
                  </span>
                  <div
                    className={cn(
                      "p-1 rounded bg-white/[0.03] border border-white/5",
                      stat.color,
                    )}
                  >
                    <stat.icon size={13} />
                  </div>
                </div>
                <div className="flex items-baseline justify-between gap-1 mt-1">
                  <p
                    className={cn(
                      "text-sm font-black tracking-tight italic",
                      stat.color,
                    )}
                  >
                    {stat.value}
                  </p>
                  <span className="text-[9px] font-mono text-white/40 tracking-wider uppercase">
                    {stat.status}
                  </span>
                </div>
              </motion.div>
            ))}

            {/* Suspend operations card beside active requests */}
            <motion.div
              initial={{ opacity: 0, y: 10 }}
              animate={{ opacity: 1, y: 0 }}
              transition={{ delay: 3 * 0.03 }}
              className="glass-card p-3 rounded-xl border border-white/5 relative group hover:border-magenta-cyber/20 transition-all flex flex-col justify-between"
            >
              <div className="flex items-center justify-between mb-1">
                <span className="text-white/30 text-[10px] font-black uppercase tracking-widest italic font-mono truncate flex items-center gap-1">
                  <ShieldAlert size={12} className={isHalted ? "text-magenta-cyber animate-pulse" : "text-white/40"} />
                  Risk Protocol
                </span>
                <span className={cn("text-[9px] font-mono font-black uppercase tracking-wider", isHalted ? "text-magenta-cyber animate-pulse" : "text-chart-green")}>
                  {isHalted ? "HALTED" : "NOMINAL"}
                </span>
              </div>
              <div className="flex items-center justify-between gap-2 mt-1">
                <button
                  onClick={() => handleSaveConfig("circuit:global", isHalted ? "OK" : "HALT")}
                  className={cn(
                    "w-full py-1 rounded-lg text-[9px] font-black uppercase tracking-wider transition-all italic text-center",
                    isHalted
                      ? "bg-magenta-cyber text-white shadow-[0_0_10px_rgba(255,0,128,0.3)] border border-white/10"
                      : "bg-magenta-cyber/10 text-magenta-cyber hover:bg-magenta-cyber hover:text-white border border-magenta-cyber/20"
                  )}
                >
                  {isHalted ? "Resume Operations" : "Suspend Operations"}
                </button>
              </div>
            </motion.div>
          </div>

          <div className="grid grid-cols-12 gap-4 flex-1 overflow-hidden min-h-0">
            {/* Main Left Column (10/12) */}
            <div className="col-span-12 xl:col-span-10 flex gap-4 h-full overflow-hidden min-h-0">

              {/* Left Group (2/3 of the width: 66%) */}
              <div className="w-[66%] flex flex-col gap-4 h-full overflow-hidden min-h-0">

                {/* Top Row: User Accepts/Confirm Failures & Unsettled/Settled Histories */}
                <div className="flex-1 flex gap-4 min-h-0">

                  {/* Column 1: User Accepts & Confirm Failures */}
                  <div className="flex-1 flex flex-col gap-4 min-h-0 overflow-hidden">
                    {/* User Accepts */}
                    <div className="flex-1 flex flex-col bg-white/[0.01] glass-card rounded-2xl border border-white/5 overflow-hidden min-h-0">
                      <div className="px-4 py-2 border-b border-white/5 flex items-center justify-between bg-white/[0.01] shrink-0">
                        <div className="flex items-center gap-1.5 text-xs font-black uppercase tracking-wider italic text-chart-green">
                          <CheckCircle2 size={13} className="text-chart-green" />
                          User Accepts
                          <InfoTooltip content="Recent quotes accepted by the client, showing confirmation status." />
                        </div>
                        <span className="text-[10px] text-white/40 font-mono">{acceptEvents.length} events</span>
                      </div>
                      <div className="flex-1 overflow-y-auto min-h-0 font-mono text-xs">
                        <table className="w-full text-left font-mono">
                          <thead className="sticky top-0 bg-[#08080A]/95 border-b border-white/5 z-10">
                            <tr>
                              <th className="px-3 py-2 font-black text-white/30 uppercase tracking-widest text-[10px]">Time</th>
                              <th className="px-3 py-2 font-black text-white/30 uppercase tracking-widest text-[10px]">Sport</th>
                              <th className="px-3 py-2 font-black text-white/30 uppercase tracking-widest text-center text-[10px]">Side</th>
                              <th className="px-3 py-2 font-black text-white/30 uppercase tracking-widest text-center text-[10px]">Status</th>
                            </tr>
                          </thead>
                          <tbody className="divide-y divide-white/5">
                            {acceptEvents.length > 0 ? (
                              acceptEvents.map((evt) => (
                                <tr key={evt.quote_id} className="hover:bg-white/[0.01] transition-colors">
                                  <td className="px-3 py-2 text-white/50 text-[10px]">{formatTime(evt.accepted_at)}</td>
                                  <td className="px-3 py-2 text-white/80 font-black text-[10px] uppercase">{evt.sport}</td>
                                  <td className="px-3 py-2 text-center">
                                    <span className={cn("px-2 py-0.5 rounded-[3px] font-black text-[10px]", evt.accepted_side?.toUpperCase() === "YES" ? "text-chart-green bg-chart-green/10" : "text-magenta-cyber bg-magenta-cyber/10")}>
                                      {evt.accepted_side?.toUpperCase() || "---"}
                                    </span>
                                  </td>
                                  <td className="px-3 py-2 text-center">
                                    {evt.status === "confirmed" ? (
                                      <span className="text-chart-green font-black uppercase italic text-[10px]">Confirmed</span>
                                    ) : evt.status === "confirm_failed" ? (
                                      <span className="text-magenta-cyber font-black uppercase italic text-[10px]">Failed</span>
                                    ) : (
                                      <span className="text-amber-400 font-black uppercase italic text-[10px] animate-pulse">Confirming...</span>
                                    )}
                                  </td>
                                </tr>
                              ))
                            ) : (
                              <tr>
                                <td colSpan={4} className="text-center py-8 text-white/30 text-[10px] uppercase font-black tracking-widest italic">
                                  No user accepts yet
                                </td>
                              </tr>
                            )}
                          </tbody>
                        </table>
                      </div>
                    </div>

                    {/* Confirm Failures */}
                    <div className="flex-1 flex flex-col bg-white/[0.01] glass-card rounded-2xl border border-white/5 overflow-hidden min-h-0">
                      <div className="px-4 py-2 border-b border-white/5 flex items-center justify-between bg-white/[0.01] shrink-0">
                        <div className="flex items-center gap-1.5 text-xs font-black uppercase tracking-wider italic text-magenta-cyber">
                          <XCircle size={13} className="text-magenta-cyber" />
                          Confirm Failures
                          <InfoTooltip content="Websocket or execution failures returned by the exchange when confirming a quote." />
                        </div>
                        <span className="text-[10px] text-white/40 font-mono">{confirmFailures.length} failures</span>
                      </div>
                      <div className="flex-1 overflow-y-auto min-h-0 font-mono text-xs">
                        <table className="w-full text-left font-mono">
                          <thead className="sticky top-0 bg-[#08080A]/95 border-b border-white/5 z-10">
                            <tr>
                              <th className="px-3 py-2 font-black text-white/30 uppercase tracking-widest text-[10px]">Time</th>
                              <th className="px-3 py-2 font-black text-white/30 uppercase tracking-widest text-[10px]">Quote</th>
                              <th className="px-3 py-2 font-black text-white/30 uppercase tracking-widest text-[10px]">Reason</th>
                            </tr>
                          </thead>
                          <tbody className="divide-y divide-white/5">
                            {confirmFailures.length > 0 ? (
                              confirmFailures.map((evt) => (
                                <tr key={evt.quote_id} className="hover:bg-white/[0.01] transition-colors">
                                  <td className="px-3 py-2 text-white/50 text-[10px] whitespace-nowrap">{formatTime(evt.accepted_at)}</td>
                                  <td className="px-3 py-2 text-white/60 text-[10px] font-mono truncate max-w-[100px]" title={evt.quote_id}>
                                    {evt.quote_id.slice(0, 8)}...
                                  </td>
                                  <td
                                    className="px-3 py-2 text-magenta-cyber text-[10px] font-mono break-all whitespace-pre-wrap cursor-pointer select-all group relative hover:bg-white/[0.02]"
                                    title="Click to copy full error message"
                                    onClick={() => {
                                      navigator.clipboard.writeText(evt.fail_reason || "Unknown error");
                                      setCopiedId(evt.quote_id);
                                      setTimeout(() => setCopiedId(null), 1500);
                                    }}
                                  >
                                    <div className="flex items-start gap-2">
                                      <span className="flex-1 font-semibold">
                                        {evt.fail_reason || "Unknown error"}
                                      </span>
                                      <span className="shrink-0 opacity-0 group-hover:opacity-100 transition-opacity p-0.5 rounded bg-white/5 text-white/60 hover:text-white mt-0.5">
                                        {copiedId === evt.quote_id ? (
                                          <Check size={10} className="text-emerald-400" />
                                        ) : (
                                          <Copy size={10} />
                                        )}
                                      </span>
                                    </div>
                                  </td>
                                </tr>
                              ))
                            ) : (
                              <tr>
                                <td colSpan={3} className="text-center py-8 text-white/30 text-[10px] uppercase font-black tracking-widest italic">
                                  No confirm failures
                                </td>
                              </tr>
                            )}
                          </tbody>
                        </table>
                      </div>
                    </div>
                  </div>

                  {/* Column 2: Unsettled Positions & Settled RFQs */}
                  <div className="flex-1 flex flex-col gap-4 min-h-0 overflow-hidden">
                    {/* Unsettled Positions */}
                    <div className="flex-1 flex flex-col bg-white/[0.01] glass-card rounded-2xl border border-white/5 overflow-hidden min-h-0">
                      <div className="px-4 py-2 border-b border-white/5 flex items-center justify-between bg-white/[0.01] shrink-0">
                        <div className="flex items-center gap-1.5 text-xs font-black uppercase tracking-wider italic text-white">
                          Unsettled Trade Position History
                          <InfoTooltip content="Active trading positions currently open on the exchange." />
                        </div>
                        <span className="px-1.5 py-0.5 rounded bg-cyan-neon/10 text-cyan-neon text-[8px] font-mono font-black tracking-normal">
                          {unsettledTrades.length} ACTIVE
                        </span>
                      </div>
                      <div className="flex-1 overflow-y-auto pr-1 min-h-0 scrollbar-thin p-3">
                        {unsettledTrades.length === 0 ? (
                          <div className="h-full flex flex-col items-center justify-center text-white/20 gap-1">
                            <TrendingUp size={16} className="text-white/10" />
                            <span className="text-[9px] font-mono uppercase tracking-widest">No Active Positions</span>
                          </div>
                        ) : (
                          <table className="w-full text-left border-collapse text-[10px]">
                            <thead>
                              <tr className="border-b border-white/5 text-[8px] font-black uppercase tracking-wider text-white/40 font-mono">
                                <th className="pb-1.5 pl-1">Trade ID</th>
                                <th className="pb-1.5">Sport</th>
                                <th className="pb-1.5">Side</th>
                                <th className="pb-1.5 text-right">Qty</th>
                                <th className="pb-1.5 text-right">Risk</th>
                                <th className="pb-1.5 text-right">Max Payout</th>
                              </tr>
                            </thead>
                            <tbody className="divide-y divide-white/[0.02]">
                              {unsettledTrades.map((trade) => {
                                const isSelected = selectedTradeId === trade.quote_id;
                                return (
                                  <tr
                                    key={trade.quote_id}
                                    onClick={() => setSelectedTradeId(trade.quote_id)}
                                    className={cn(
                                      "hover:bg-white/[0.02] cursor-pointer transition-colors group",
                                      isSelected && "bg-white/[0.04]"
                                    )}
                                  >
                                    <td className={cn(
                                      "py-2 font-mono text-[9px] pl-1 transition-colors",
                                      isSelected ? "text-cyan-neon font-black" : "text-white/50 group-hover:text-white"
                                    )}>
                                      #{trade.quote_id.slice(0, 8)}
                                    </td>
                                    <td className="py-2 font-black italic uppercase text-white/80">
                                      {trade.sport}
                                    </td>
                                    <td className="py-2">
                                      <span className={cn(
                                        "px-1.5 py-0.5 rounded text-[8px] font-mono font-black italic tracking-wide",
                                        trade.accepted_side === "YES"
                                          ? "bg-cyan-neon/10 text-cyan-neon border border-cyan-neon/20"
                                          : "bg-magenta-cyber/10 text-magenta-cyber border border-magenta-cyber/20"
                                      )}>
                                        {trade.accepted_side}
                                      </span>
                                    </td>
                                    <td className="py-2 text-right font-mono font-black text-white/70">
                                      {trade.contracts_fp}
                                    </td>
                                    <td className="py-2 text-right font-mono text-white/70">
                                      {formatCurrency(trade.cost_cents)}
                                    </td>
                                    <td className="py-2 text-right font-mono text-cyan-neon">
                                      {formatCurrency(trade.max_payout_cents)}
                                    </td>
                                  </tr>
                                );
                              })}
                            </tbody>
                          </table>
                        )}
                      </div>
                    </div>

                    {/* Settled RFQs */}
                    <div className="flex-1 flex flex-col bg-white/[0.01] glass-card rounded-2xl border border-white/5 overflow-hidden min-h-0">
                      <div className="px-4 py-2 border-b border-white/5 flex items-center justify-between bg-white/[0.01] shrink-0">
                        <div className="flex items-center gap-1.5 text-xs font-black uppercase tracking-wider italic text-white">
                          Settled RFQ History
                          <InfoTooltip content="Archived record of fully settled trading positions." />
                        </div>
                        <span className="px-1.5 py-0.5 rounded bg-green/10 text-chart-green border border-chart-green/20 text-[8px] font-mono font-black tracking-normal">
                          {settledTrades.length} SETTLED
                        </span>
                      </div>
                      <div className="flex-1 overflow-y-auto pr-1 min-h-0 scrollbar-thin p-3">
                        {settledTrades.length === 0 ? (
                          <div className="h-full flex flex-col items-center justify-center text-white/20 gap-1">
                            <TrendingUp size={16} className="text-white/10" />
                            <span className="text-[9px] font-mono uppercase tracking-widest">No Settled Fills</span>
                          </div>
                        ) : (
                          <table className="w-full text-left border-collapse text-[10px]">
                            <thead>
                              <tr className="border-b border-white/5 text-[8px] font-black uppercase tracking-wider text-white/40 font-mono">
                                <th className="pb-1.5 pl-1">Trade ID</th>
                                <th className="pb-1.5">Sport</th>
                                <th className="pb-1.5">Side</th>
                                <th className="pb-1.5 text-right">Result</th>
                                <th className="pb-1.5 text-right">P&L</th>
                              </tr>
                            </thead>
                            <tbody className="divide-y divide-white/[0.02]">
                              {settledTrades.map((trade) => {
                                const isSelected = selectedTradeId === trade.quote_id;
                                const pnl = trade.pnl_cents || 0;
                                const isProfit = pnl >= 0;
                                return (
                                  <tr
                                    key={trade.quote_id}
                                    onClick={() => setSelectedTradeId(trade.quote_id)}
                                    className={cn(
                                      "hover:bg-white/[0.02] cursor-pointer transition-colors group",
                                      isSelected && "bg-white/[0.04]"
                                    )}
                                  >
                                    <td className={cn(
                                      "py-2 font-mono text-[9px] pl-1 transition-colors",
                                      isSelected ? "text-cyan-neon font-black" : "text-white/50 group-hover:text-white"
                                    )}>
                                      #{trade.quote_id.slice(0, 8)}
                                    </td>
                                    <td className="py-2 font-black italic uppercase text-white/80">
                                      {trade.sport}
                                    </td>
                                    <td className="py-2">
                                      <span className={cn(
                                        "px-1.5 py-0.5 rounded text-[8px] font-mono font-black italic tracking-wide",
                                        trade.accepted_side === "YES"
                                          ? "bg-cyan-neon/10 text-cyan-neon border border-cyan-neon/20"
                                          : "bg-magenta-cyber/10 text-magenta-cyber border border-magenta-cyber/20"
                                      )}>
                                        {trade.accepted_side}
                                      </span>
                                    </td>
                                    <td className="py-2 text-right font-mono font-black text-white/70">
                                      {trade.market_result || "N/A"}
                                    </td>
                                    <td className={cn(
                                      "py-2 text-right font-mono font-black",
                                      isProfit ? "text-chart-green" : "text-magenta-cyber"
                                    )}>
                                      {isProfit ? "+" : ""}{formatCurrency(pnl)}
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
                </div>

                {/* Bottom Panel: Strategy Execution & Risk Overrides */}
                <div className="h-[135px] flex bg-white/[0.01] glass-card rounded-2xl border border-white/5 overflow-hidden p-3.5 shrink-0 gap-6">
                  {/* Left Column: Vig settings */}
                  <div className="flex-1 flex flex-col min-w-0">
                    <div className="flex justify-between items-center mb-2 shrink-0">
                      <span className="text-[10px] text-white/50 font-black italic uppercase tracking-[0.1em] flex items-center gap-1.5">
                        <Dices size={12} className="text-cyan-neon" /> Active
                        Strategy Overrides
                      </span>
                    </div>

                    <div className="grid grid-cols-3 gap-2 flex-1 min-h-0">
                      {[
                        { label: "Double Leg Vig", key: "config:vig:leg:2" },
                        { label: "Triple Leg Vig", key: "config:vig:leg:3" },
                        { label: "Parlay (4+) Vig", key: "config:vig:leg:4" },
                      ].map((item) => (
                        <ConfigField
                          key={item.key}
                          label={item.label}
                          configKey={item.key}
                          value={config[item.key] || "0"}
                          isPercentage={true}
                          onSave={handleSaveConfig}
                          themeColor="cyan"
                        />
                      ))}
                    </div>
                  </div>

                  {/* Vertical Divider */}
                  <div className="w-[1px] bg-white/5 self-stretch" />

                  {/* Right Column: Exposure limit settings */}
                  <div className="flex-1 flex flex-col min-w-0">
                    <div className="flex justify-between items-center mb-2 shrink-0">
                      <span className="text-[10px] text-white/50 font-black italic uppercase tracking-[0.1em] flex items-center gap-1.5">
                        <ShieldAlert size={12} className="text-magenta-cyber" /> Active Risk Limits
                      </span>
                      <span className="text-[8px] text-magenta-cyber font-black tracking-[0.1em] uppercase px-1.5 py-0.5 rounded bg-magenta-cyber/10 border border-magenta-cyber/20 animate-pulse">
                        Dynamic Engine Connect
                      </span>
                    </div>

                    <div className="grid grid-cols-3 gap-2 flex-1 min-h-0">
                      {[
                        { label: "Max Leg Exp", key: "config:limit:leg" },
                        { label: "Max Sport Exp", key: "config:limit:sport" },
                        { label: "Max Daily Exp", key: "config:limit:daily" },
                      ].map((item) => (
                        <ConfigField
                          key={item.key}
                          label={item.label}
                          configKey={item.key}
                          value={config[item.key] || "0"}
                          isCurrency={true}
                          onSave={handleSaveConfig}
                          themeColor="magenta"
                        />
                      ))}
                    </div>
                  </div>
                </div>

              </div>

              {/* Column 3: Leg Structure & Pricing */}
              <div className="w-[34%] flex flex-col bg-white/[0.01] glass-card rounded-2xl border border-white/5 overflow-hidden h-full min-h-0">
                <div className="px-4 py-2.5 border-b border-white/5 flex items-center justify-between bg-white/[0.01] shrink-0">
                  <h2 className="text-[11px] font-black uppercase tracking-wider text-white italic flex items-center gap-1.5">
                    <Target size={13} className="text-cyan-neon" />
                    Leg Structure & Pricing
                    <InfoTooltip content="Detailed view of the legs, odds, pricing, and edge for the selected RFQ/position." />
                  </h2>
                  <span className="text-[10px] text-white/40 font-mono tracking-widest">{selectedTradeId ? `${selectedTradeId.slice(0, 8)}...` : "SELECT A POSITION"}</span>
                </div>

                <div className="flex-1 overflow-y-auto p-4 space-y-4 min-h-0 scrollbar-hide">
                  {(() => {
                    const selectedTrade = unsettledTrades.find(t => t.quote_id === selectedTradeId) || settledTrades.find(t => t.quote_id === selectedTradeId);
                    if (!selectedTrade) {
                      return (
                        <div className="h-full flex flex-col items-center justify-center text-white/20 italic tracking-widest font-black uppercase text-[10px] gap-2">
                          <TrendingUp size={24} className="opacity-30" />
                          <span>Select a position to view leg breakdown</span>
                        </div>
                      );
                    }

                    const isYes = selectedTrade.accepted_side === "YES";
                    const isSettled = selectedTrade.pnl_cents !== undefined && selectedTrade.pnl_cents !== null && selectedTrade.market_result !== undefined && selectedTrade.market_result !== null;
                    const pnl = selectedTrade.pnl_cents || 0;
                    const isProfit = pnl >= 0;
                    const color = isSettled
                      ? (isProfit ? "chart-green" : "magenta-cyber")
                      : (isYes ? "cyan-neon" : "magenta-cyber");
                    let legs = selectedTrade.legs || [];
                    if (legs.length === 0 && selectedTrade.market_ticker) {
                      legs = [{
                        market_ticker: selectedTrade.market_ticker,
                        side: selectedTrade.accepted_side?.toLowerCase() || "yes",
                        implied_prob: "N/A",
                        fair_prob: "N/A",
                        quoted_prob: "N/A"
                      }];
                    }
                    const firstLeg = legs[0] || {};
                    const title = isSettled
                      ? `🏆 SETTLED — ${isProfit ? "PROFIT" : "LOSS"}`
                      : (isYes ? "⚽️ RFQ YES POSITION" : "🎉 RFQ NO POSITION");

                    return (
                      <div className="space-y-4">
                        {/* Status header card */}
                        <div className={cn("bg-[#08080A]/50 border rounded-xl p-4 flex flex-col gap-3 group transition-all text-[10px]",
                          color === "chart-green" ? "border-chart-green/30" : color === "cyan-neon" ? "border-cyan-neon/30" : "border-magenta-cyber/30"
                        )}>
                          <div className="flex items-center justify-between">
                            <h3 className={cn("text-[11px] font-black uppercase tracking-widest flex items-center gap-1.5 italic", `text-${color}`)}>
                              {isSettled ? <Target size={13} /> : isYes ? <TrendingUp size={13} /> : <Activity size={13} />} {title}
                            </h3>
                            <span className="text-[10px] text-white/40 font-mono tracking-widest">
                              {selectedTrade.confirmed_at
                                ? new Date(selectedTrade.confirmed_at).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit' })
                                : '---'}
                            </span>
                          </div>

                          <div className="grid grid-cols-2 gap-2.5 text-[10px] font-mono uppercase tracking-widest">
                            <div className="flex flex-col gap-0.5">
                              <span className="text-white/30">Contracts / Position</span>
                              <span className="text-white font-black text-xs">
                                {selectedTrade.contracts_fp} <span className={cn("italic", isYes ? "text-cyan-neon" : "text-magenta-cyber")}>{selectedTrade.accepted_side} SIDE</span>
                              </span>
                            </div>
                            <div className="flex flex-col gap-0.5 text-right">
                              <span className="text-white/30">{isSettled ? "Realized P&L" : "Cost / Max Win"}</span>
                              <span className={cn("font-black text-xs", isSettled ? (isProfit ? "text-chart-green" : "text-magenta-cyber") : "text-white")}>
                                {isSettled
                                  ? formatCurrency(pnl)
                                  : `${formatCurrency(selectedTrade.cost_cents)} / ${formatCurrency(selectedTrade.max_payout_cents)}`}
                              </span>
                            </div>
                            <div className="flex flex-col gap-0.5">
                              <span className="text-white/30">Prices</span>
                              <span className="text-white font-black">
                                YES: {firstLeg.quoted_prob || firstLeg.implied_prob || "?"}% | NO: {firstLeg.quoted_prob || firstLeg.implied_prob ? `${100 - parseInt(firstLeg.quoted_prob || firstLeg.implied_prob)}%` : "?"}
                              </span>
                            </div>
                            <div className="flex flex-col gap-0.5 text-right">
                              <span className="text-white/30">Edge / Fair</span>
                              <span className="text-chart-green font-black">
                                {firstLeg.overall_edge || firstLeg.edge || "0.0"}% / {firstLeg.overall_fair || firstLeg.fair_prob || "0.0"}%
                              </span>
                            </div>
                            {isSettled ? (
                              <div className="flex flex-col gap-0.5">
                                <span className="text-white/30">Outcome</span>
                                <span className="text-white font-black text-xs">
                                  MARKET RESOLVED {selectedTrade.market_result}
                                </span>
                              </div>
                            ) : (
                              <div className="flex flex-col gap-0.5">
                                <span className="text-white/30">Net Profit Target</span>
                                <span className="text-chart-green font-black text-xs">
                                  +{formatCurrency(selectedTrade.max_payout_cents - selectedTrade.cost_cents)}
                                </span>
                              </div>
                            )}
                            <div className="flex flex-col gap-0.5 text-right">
                              <span className="text-white/30">Total Legs</span>
                              <span className="text-white font-black text-xs">
                                {legs.length}
                              </span>
                            </div>
                          </div>

                          <div className="mt-1 space-y-2">
                            <h4 className="text-[9px] text-white/40 uppercase tracking-widest font-black mb-1">Legs ({legs.length})</h4>
                            {legs.map((leg: any, i: number) => {
                              let displayName = parseTickerToBet(leg.market_ticker);
                              let displaySub = leg.market_ticker;
                              
                              if (leg.title) {
                                const selectionName = leg.side === "no" ? (leg.no_sub_title || "No") : (leg.yes_sub_title || "Yes");
                                displayName = selectionName;
                                displaySub = leg.subtitle ? `${leg.subtitle} | ${leg.title}` : leg.title;
                              }

                              return (
                                <div key={i} className="flex flex-col gap-1.5 text-[10px] font-mono bg-white/[0.02] p-2 rounded border border-white/5">
                                  <div className="flex justify-between items-start gap-2">
                                    <div className="flex flex-col min-w-0 flex-1">
                                      <span className="text-cyan-neon font-bold text-[10px] tracking-wide leading-snug" title={leg.title || leg.market_ticker}>
                                        {displayName}
                                      </span>
                                      <span className="text-white/60 text-[8px] tracking-tight mt-0.5">
                                        {displaySub}
                                      </span>
                                      {leg.title && (
                                        <span className="text-white/30 text-[7px] tracking-tight font-mono select-all truncate mt-0.5" title={leg.market_ticker}>
                                          {leg.market_ticker}
                                        </span>
                                      )}
                                    </div>
                                    <div className="flex items-center gap-1.5 shrink-0 pt-0.5">
                                      {(() => {
                                        const prob = leg.quoted_prob || leg.implied_prob || "0";
                                        const odds = leg.odds || getAmericanOdds(prob);
                                        return (
                                          <>
                                            {odds && (
                                              <span className="text-magenta-cyber font-black text-[10px]">
                                                {odds}
                                              </span>
                                            )}
                                            {prob !== "0" && (
                                              <span className="text-white/40 text-[9px]">
                                                ({parseFloat(prob).toFixed(1)}%)
                                              </span>
                                            )}
                                          </>
                                        );
                                      })()}
                                      <span className={cn("font-bold text-[9px] px-1 py-0.5 rounded bg-white/[0.04] text-white/60")}>
                                        {leg.side}
                                      </span>
                                    </div>
                                  </div>
                                  <div className="flex justify-between text-[9px] text-white/40">
                                    <span>Implied: {leg.implied_prob || "N/A"}%</span>
                                    <span>Fair: {leg.fair_prob || "N/A"}%</span>
                                    <span>Quoted: {leg.quoted_prob || "N/A"}%</span>
                                  </div>
                                </div>
                              );
                            })}
                          </div>
                        </div>

                        {/* Diagnostic details section */}
                        <div className="glass-card bg-white/[0.01] border border-white/5 rounded-xl p-3 text-[10px] space-y-2 font-mono uppercase tracking-wider">
                          <div className="flex justify-between">
                            <span className="text-white/30">Quote ID</span>
                            <span className="text-white/80">{selectedTrade.quote_id}</span>
                          </div>
                          <div className="flex justify-between">
                            <span className="text-white/30">Request ID</span>
                            <span className="text-white/80">{selectedTrade.quote_req_id}</span>
                          </div>
                          <div className="flex justify-between">
                            <span className="text-white/30">Sport Ticker</span>
                            <span className="text-white font-black italic text-cyan-neon">{selectedTrade.sport}</span>
                          </div>
                          {selectedTrade.latency_ms !== undefined && selectedTrade.latency_ms !== null && (
                            <div className="flex justify-between">
                              <span className="text-white/30">Quoting Speed</span>
                              <span className="text-magenta-cyber font-black font-mono">
                                {typeof selectedTrade.latency_ms === 'string' 
                                  ? parseFloat(selectedTrade.latency_ms).toFixed(2) 
                                  : Number(selectedTrade.latency_ms).toFixed(2)} ms
                              </span>
                            </div>
                          )}
                        </div>
                      </div>
                    );
                  })()}
                </div>
              </div>
            </div>

            {/* Right Column: Risk & Control (2/12) */}
            <div
              id="risk"
              className="col-span-12 xl:col-span-2 flex flex-col gap-4 h-full overflow-hidden min-h-0"
            >
              {/* Pending Exposure Tracker (Leak Monitor) */}
              <div className="glass-card rounded-2xl border border-white/5 p-4 shadow-2xl h-[200px] flex flex-col shrink-0">
                <h2 className="text-[11px] font-black uppercase tracking-widest text-white italic mb-3 flex items-center gap-1.5">
                  <TrendingUp size={14} className="text-magenta-cyber animate-pulse" />
                  Pending Exposure Leak Monitor
                </h2>
                <div className="flex-1 space-y-3.5 overflow-y-auto pr-1 scrollbar-hide text-[10px]">
                  {/* Daily Total Pending */}
                  <div className="space-y-1">
                    <div className="flex justify-between font-black uppercase tracking-widest italic text-magenta-cyber">
                      <span>DAILY TOTAL PENDING</span>
                      <span>
                        {formatCurrency(stats?.pending_exposure_cents?.daily_total || 0)}
                      </span>
                    </div>
                    <div className="h-1.5 w-full bg-white/5 rounded-full overflow-hidden">
                      <div
                        className="h-full rounded-full transition-all duration-1000 bg-magenta-cyber shadow-[0_0_8px_#FF0080]"
                        style={{
                          width: `${Math.min(
                            ((stats?.pending_exposure_cents?.daily_total || 0) / 3000) * 100,
                            100
                          )}%`,
                        }}
                      />
                    </div>
                  </div>

                  {/* Sport Specific Pending */}
                  {stats?.pending_exposure_cents &&
                    Object.entries(stats.pending_exposure_cents)
                      .filter(([sport]) => sport !== "daily_total")
                      .map(([sport, val]) => {
                        const limit = 2000; // default sport limit
                        const pct = Math.min((val / limit) * 100, 100);
                        return (
                          <div key={sport} className="space-y-1">
                            <div className="flex justify-between font-black uppercase tracking-widest italic">
                              <span className="text-white/40">{sport} PENDING</span>
                              <span className="text-white/85">
                                {formatCurrency(val)}
                              </span>
                            </div>
                            <div className="h-1.5 w-full bg-white/5 rounded-full overflow-hidden">
                              <div
                                className={cn(
                                  "h-full rounded-full transition-all duration-1000",
                                  pct > 85
                                    ? "bg-magenta-cyber shadow-[0_0_8px_#FF0080]"
                                    : "bg-cyan-neon",
                                )}
                                style={{ width: `${pct}%` }}
                              />
                            </div>
                          </div>
                        );
                      })}
                </div>
                <div className="mt-2.5 pt-2.5 border-t border-white/5 text-center text-[9px] font-black text-white/20 uppercase tracking-[0.2em] italic shrink-0">
                  Total Pending Hold: {formatCurrency(stats?.pending_exposure_cents?.daily_total || 0)}
                </div>
              </div>

              {/* Node Integrity Matrix */}
              <div className="glass-card rounded-2xl border border-white/5 p-4 shadow-2xl flex-1 flex flex-col bg-white/[0.01] min-h-0 overflow-hidden">
                <h2 className="text-[11px] font-black uppercase tracking-widest text-white italic mb-4 flex items-center gap-1.5 shrink-0">
                  <Server size={14} className="text-cyan-neon" />
                  Node Integrity Matrix
                </h2>
                <div className="flex-1 overflow-y-auto space-y-3.5 font-mono text-[10px] uppercase font-black tracking-widest pr-1">
                  <div className="flex justify-between items-center group">
                    <span className="text-white/40 group-hover:text-white/60 transition-colors flex items-center gap-2">
                      <div
                        className={cn(
                          "w-1 h-1 rounded-full",
                          !stats
                            ? "bg-magenta-cyber shadow-[0_0_4px_#FF0080]"
                            : "bg-chart-green shadow-[0_0_4px_#00E676]",
                        )}
                      />
                      Postgres
                    </span>
                    <span
                      className={cn(
                        !stats ? "text-magenta-cyber" : "text-chart-green",
                      )}
                    >
                      {!stats ? "FAIL" : "STABLE"}
                    </span>
                  </div>
                  <div className="flex justify-between items-center group">
                    <span className="text-white/40 group-hover:text-white/60 transition-colors flex items-center gap-2">
                      <div
                        className={cn(
                          "w-1 h-1 rounded-full",
                          !stats
                            ? "bg-magenta-cyber shadow-[0_0_4px_#FF0080]"
                            : "bg-chart-green shadow-[0_0_4px_#00E676]",
                        )}
                      />
                      Redis L1
                    </span>
                    <span
                      className={cn(
                        !stats ? "text-magenta-cyber" : "text-chart-green",
                      )}
                    >
                      {!stats ? "FAIL" : "STABLE"}
                    </span>
                  </div>
                  <div className="flex justify-between items-center group">
                    <span className="text-white/40 group-hover:text-white/60 transition-colors flex items-center gap-2">
                      <div
                        className={cn(
                          "w-1 h-1 rounded-full",
                          (stats?.safety.error_count || 0) > 0
                            ? "bg-magenta-cyber shadow-[0_0_4px_#FF0080]"
                            : "bg-chart-green shadow-[0_0_4px_#00E676]",
                        )}
                      />
                      Safety
                    </span>
                    <span
                      className={cn(
                        stats?.safety.error_count === 0
                          ? "text-chart-green"
                          : "text-warning",
                      )}
                    >
                      {stats?.safety.error_count || 0} Issues
                    </span>
                  </div>
                  <div className="flex justify-between items-center group">
                    <span className="text-white/40 group-hover:text-white/60 transition-colors flex items-center gap-2">
                      <div
                        className={cn(
                          "w-1 h-1 rounded-full",
                          !stats
                            ? "bg-magenta-cyber shadow-[0_0_4px_#FF0080]"
                            : "bg-chart-green shadow-[0_0_4px_#00E676]",
                        )}
                      />
                      Feed
                    </span>
                    <span
                      className={cn(
                        !stats ? "text-magenta-cyber" : "text-chart-green",
                      )}
                    >
                      {!stats
                        ? "OFFLINE"
                        : `STABLE (${stats.safety.ws_latency_ms?.toFixed(0)}ms)`}
                    </span>
                  </div>
                </div>
              </div>

              {/* Manual Funding Control */}
              <div className="glass-card rounded-2xl border border-white/5 p-4 shadow-2xl flex flex-col shrink-0 bg-[#0A0A0C]/50 relative">
                <h2 className="text-[11px] font-black uppercase tracking-widest text-white italic mb-3 flex items-center gap-1.5 shrink-0 font-display">
                  <ArrowUpRight size={14} className="text-cyan-neon" />
                  Manual Funding Control
                </h2>
                <div className="flex-1 flex flex-col min-h-0 justify-center relative">
                  {!isHalted ? (
                    <div className="text-center py-2 text-white/20 text-[9px] font-black uppercase tracking-widest leading-normal">
                      ⚠️ Suspend / Halt the bot
                      <br />
                      before updating funds.
                    </div>
                  ) : (
                    <div className="space-y-2">
                      <div className="flex items-center gap-1 bg-white/[0.02] border border-white/10 rounded-lg px-2 py-0.5">
                        <span className="text-[10px] text-white/30 font-bold font-mono">$</span>
                        <input
                          type="number"
                          step="0.01"
                          value={fundAmount}
                          onChange={(e) => setFundAmount(e.target.value)}
                          placeholder="0.00"
                          disabled={submittingFund}
                          className="bg-transparent text-white font-mono text-[10px] font-black focus:outline-none w-full"
                        />
                      </div>
                      <div className="flex gap-2">
                        <button
                          type="button"
                          onClick={() => handleFundingAction("deposit")}
                          disabled={submittingFund || !fundAmount}
                          className="flex-1 py-1 rounded bg-cyan-neon/10 hover:bg-cyan-neon hover:text-black border border-cyan-neon/20 text-cyan-neon text-[9px] font-black uppercase tracking-wider transition-all italic text-center disabled:opacity-50 font-display font-black"
                        >
                          {submittingFund && fundActionType === "deposit" ? (
                            <Loader2 className="animate-spin inline mr-1" size={10} />
                          ) : "Deposit"}
                        </button>
                        <button
                          type="button"
                          onClick={() => handleFundingAction("withdraw")}
                          disabled={submittingFund || !fundAmount}
                          className="flex-1 py-1 rounded bg-magenta-cyber/10 hover:bg-magenta-cyber hover:text-white border border-magenta-cyber/20 text-magenta-cyber text-[9px] font-black uppercase tracking-wider transition-all italic text-center disabled:opacity-50 font-display font-black"
                        >
                          {submittingFund && fundActionType === "withdraw" ? (
                            <Loader2 className="animate-spin inline mr-1" size={10} />
                          ) : "Withdraw"}
                        </button>
                      </div>
                      {fundError && (
                        <div className="text-[8px] text-magenta-cyber font-black uppercase tracking-wider text-center select-all leading-tight max-h-[30px] overflow-y-auto">
                          {fundError}
                        </div>
                      )}
                      {fundSuccess && (
                        <div className="text-[8px] text-chart-green font-black uppercase tracking-wider text-center leading-tight">
                          {fundSuccess}
                        </div>
                      )}
                    </div>
                  )}
                </div>
              </div>
            </div>
          </div>
        </div>
      </main>
    </div>
  );
}
