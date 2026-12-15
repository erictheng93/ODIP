import type { operations, components } from './api.gen'

export type Dashboard = operations['getDashboard']['responses'][200]
export type Quantity = components['schemas']['Decimal']

// @ts-expect-error Quantities must travel as decimal strings.
const invalid: Quantity = 0.5
