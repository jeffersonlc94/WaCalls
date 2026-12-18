import { useMutation } from "@tanstack/react-query";
import { toastError } from "@/lib/errors";
import { openAdaptiveCall } from "@/lib/webrtc";
import { startCall } from "@/services/calls";
import { registerOwnConnection } from "@/stores/calls";

export const useStartCall = (sid: string, micId: string | null) =>
  useMutation({
    mutationFn: async (vars: { phone: string; record: boolean }) => {
      const { call } = await startCall(sid, vars.phone, vars.record);
      const conn = await openAdaptiveCall(sid, call.callId, micId);
      registerOwnConnection(call.callId, conn);
      return call.callId;
    },
    onError: toastError,
  });
