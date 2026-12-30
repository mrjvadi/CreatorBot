// Shared reads for the shell and the dashboards (see shared.ts). Same calls the
// pages already made; nothing new is asked of the server.
import { adminWithdrawals, api, type InstanceList, type PurchaseList, type Server, type Stats, type Wallet, type WithdrawTotals, type AdsStats } from './api'
import { refreshShared, useShared } from './shared'
import type { Loaded } from './lib'

const load = {
  instances: () => api.instances(),
  wallet: () => api.wallet(),
  purchases: () => api.purchases(),
  stats: () => api.admin.stats(),
  wd: () => adminWithdrawals.totals(),
  servers: () => api.admin.servers().then((r) => r.items),
  ads: () => api.adminAds.stats(),
  adminPurchases: () => api.admin.purchases(100, 0),
  adminInstances: () => api.admin.instances(200, 0),
}

type O = { poll?: number; enabled?: boolean; maxAge?: number }
export const useBots = (o?: O): [Loaded<InstanceList>, () => void] => useShared('instances', load.instances, o)
export const useWallet = (o?: O): [Loaded<Wallet>, () => void] => useShared('wallet', load.wallet, o)
export const usePurchases = (o?: O): [Loaded<PurchaseList>, () => void] => useShared('purchases', load.purchases, o)
export const useAdminStats = (o?: O): [Loaded<Stats>, () => void] => useShared('admin.stats', load.stats, o)
export const useAdminWithdrawals = (o?: O): [Loaded<WithdrawTotals>, () => void] => useShared('admin.wd', load.wd, o)
export const useAdminServers = (o?: O): [Loaded<Server[]>, () => void] => useShared('admin.servers', load.servers, o)
export const useAdsStats = (o?: O): [Loaded<AdsStats>, () => void] => useShared('admin.ads', load.ads, o)
export const useAdminPurchases = (o?: O): [Loaded<PurchaseList>, () => void] => useShared('admin.purchases', load.adminPurchases, o)
export const useAdminInstances = (o?: O): [Loaded<InstanceList>, () => void] => useShared('admin.instances', load.adminInstances, o)

/** after a money page opens, the money-related reads are refreshed once */
export function refreshMoney() {
  refreshShared('wallet', load.wallet)
  refreshShared('purchases', load.purchases)
  refreshShared('instances', load.instances)
}
