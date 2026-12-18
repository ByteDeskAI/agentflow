import type { ReactElement } from 'react';

interface BrandProps { compact?: boolean }

export function Brand({ compact }: BrandProps): ReactElement {
  return (
    <span className="brand" aria-label="ByteDeskAI Agentflow">
      <img src={import.meta.env.BASE_URL + "bytedesk-pilot.png"} width="24" height="24" alt="" style={{ objectFit: 'contain' }} />
      {compact ? null : <b>ByteDeskAI · Agentflow</b>}
    </span>
  );
}
