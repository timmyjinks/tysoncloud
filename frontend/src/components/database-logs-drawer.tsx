import { useDatabaseLogStream } from "@/lib/logs/use-log-stream";
import { LogsDrawer } from "@/components/logs-drawer";

type DatabaseLogsDrawerProps = {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  projectId: string;
  databaseId: string;
  databaseName: string;
};

export function DatabaseLogsDrawer({ open, onOpenChange, projectId, databaseId, databaseName }: DatabaseLogsDrawerProps) {
  const { lines, status, clear, firstLineNumber } = useDatabaseLogStream(projectId, databaseId, open);
  return (
    <LogsDrawer
      open={open}
      onOpenChange={onOpenChange}
      serviceName={databaseName}
      lines={lines}
      status={status}
      clear={clear}
      firstLineNumber={firstLineNumber}
    />
  );
}
