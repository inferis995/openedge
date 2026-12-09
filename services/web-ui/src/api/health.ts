import api from './client';
import type { ServerVersion } from '@/lib/version';

export interface SystemHealth {
  db: { ok: boolean; latency_ms: number; open_connections: number; in_use: number };
  redis: { ok: boolean; latency_ms: number } | null;
  memory: { alloc_mb: number; sys_mb: number; num_gc: number };
  goroutines: number;
  uptime_seconds: number;
}

export interface DBStatsResponse {
  db_size_mb: number;
  historian_rows: number;
  historian_size_mb: number;
  oldest_ts?: string;
  newest_ts?: string;
  tables: Array<{ table: string; rows: number; size_mb: number }>;
}

export const healthApi = {
  detailed: (): Promise<SystemHealth> =>
    api.get('/health/detailed').then(r => r.data),
  dbStats: (): Promise<DBStatsResponse> =>
    api.get('/db/stats').then(r => r.data),
  /** The release the server runs (docs/development/RELEASES.md). */
  version: (): Promise<ServerVersion> =>
    api.get('/system/version').then(r => r.data),
};
