/** creatorLabel names who created an MCP client or a webhook. */
export function creatorLabel(x: { created_by: string; created_by_name: string }) {
  return x.created_by_name || (x.created_by ? 'A deleted account' : 'Unknown')
}
