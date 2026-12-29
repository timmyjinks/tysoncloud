import { useLogStream } from "@/lib/logs/use-log-stream";
import { LogsDrawer } from "@/components/logs-drawer";

type ServiceLogsDrawerProps = {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  projectId: string;
  serviceId: string;
  serviceName: string;
};

export function ServiceLogsDrawer({ open, onOpenChange, projectId, serviceId, serviceName }: ServiceLogsDrawerProps) {
  const { lines, status, clear, firstLineNumber } = useLogStream(projectId, serviceId, open);
  return (
    <LogsDrawer
      open={open}
      onOpenChange={onOpenChange}
      serviceName={serviceName}
      lines={lines}
      status={status}
      clear={clear}
      firstLineNumber={firstLineNumber}
    />
  );
}
