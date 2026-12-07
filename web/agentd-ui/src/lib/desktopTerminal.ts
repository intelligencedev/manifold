export interface TerminalInfo {
  id: string;
  directory: string;
  shell: string;
}

export interface TerminalBridge {
  Open(chat: string, cols: number, rows: number): Promise<TerminalInfo>;
  Read(
    chat: string,
    id: string,
    offset: number,
  ): Promise<{
    data: string | null;
    next: number;
    truncated: boolean;
    more: boolean;
    done: boolean;
  }>;
  Write(chat: string, id: string, data: string): Promise<void>;
  Resize(chat: string, id: string, cols: number, rows: number): Promise<void>;
  End(chat: string, id: string): Promise<void>;
}

export function desktopTerminalBridge(): TerminalBridge | undefined {
  const host = window as Window & {
    go?: { agentd?: { ChatTerminals?: TerminalBridge } };
  };
  return host.go?.agentd?.ChatTerminals;
}
