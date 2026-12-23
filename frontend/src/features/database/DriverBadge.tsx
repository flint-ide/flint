import { driverInfo } from './lib/drivers'

/** The engine's two letters in its color. */
export function DriverBadge({ driver }: { driver: string }) {
  return <span className={`driver-badge ${driver}`}>{driverInfo(driver).badge}</span>
}
