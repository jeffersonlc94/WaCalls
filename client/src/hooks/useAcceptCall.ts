import { useMutation } from "@tanstack/react-query";
import { errorInfo, toastError } from "@/lib/errors";
import { openAdaptiveCall } from "@/lib/webrtc";
import { acceptCall, endCall } from "@/services/calls";
import { registerOwnConnection, clearIncoming } from "@/stores/calls";

export const useAcceptCall = (micId: string | null) =>
  useMutation({
    mutationFn: async (vars: { sid: string; callId: string }) => {
      const res = await acceptCall(vars.sid, vars.callId);
      try {
        const conn = await openAdaptiveCall(vars.sid, res.call.callId, micId);
        registerOwnConnection(res.call.callId, conn);
      } catch (wrtcErr) {
        try {
          await endCall(vars.sid, res.call.callId);
        } catch {}
        throw wrtcErr;
      }
      clearIncoming();
      return res.call.callId;
    },
    onError: (e: Error) => {
      if (errorInfo(e).status === 409) {
        clearIncoming();
        return;
      }
      toastError(e);
    },
  });
