import { AGENT } from './route'

export const GROUPS = AGENT + '/groups'
export const route = (id: number) => `${GROUPS}/${id}`
