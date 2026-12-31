/** Size of each kind of node on the map (and of a group bubble), in map pixels. */
export const NODE_SIZES: Record<string, { width: number; height: number }> = {
  device: { width: 220, height: 60 },
  unmanaged: { width: 200, height: 56 },
  segment: { width: 240, height: 56 },
  client: { width: 200, height: 38 },
  app: { width: 180, height: 34 },
  wan: { width: 180, height: 56 },
  ssid: { width: 190, height: 26 },
  group: { width: 150, height: 44 },
}

/** A client table: its title, then one row per client (and a heading per section when split). */
export const TABLE = { width: 250, title: 34, row: 34, section: 22, padding: 8 }

/** Size of a group on the map: a bubble, or a table that grows with its rows. */
export function groupSize(g: { table?: string; clients: unknown[]; sections?: unknown[] }): {
  width: number
  height: number
} {
  if (g.table === undefined) return NODE_SIZES.group!
  const headings = (g.sections?.length ?? 0) * TABLE.section
  return {
    width: TABLE.width,
    height: TABLE.title + g.clients.length * TABLE.row + headings + TABLE.padding,
  }
}
