import { getCurrentScope, onScopeDispose, ref } from "vue";
import { fetchChatLLMRequests, fetchLLMRequestContext } from "@/api/chat";
import type {
  ChatLLMRequestContext,
  ChatLLMRequestSummary,
} from "@/types/chat";

export function useContextInspector() {
  const open = ref(false);
  const sessionId = ref("");
  const messageId = ref("");
  const requests = ref<ChatLLMRequestSummary[]>([]);
  const selectedRequestId = ref("");
  const selectedContext = ref<ChatLLMRequestContext | null>(null);
  const loading = ref(false);
  const contextLoading = ref(false);
  const error = ref("");

  let listRequest: AbortController | undefined;
  let detailRequest: AbortController | undefined;

  async function inspect(nextSessionId: string, nextMessageId: string) {
    close();
    const request = new AbortController();
    listRequest = request;
    sessionId.value = nextSessionId;
    messageId.value = nextMessageId;
    open.value = true;
    loading.value = true;

    try {
      const list = await fetchChatLLMRequests(
        nextSessionId,
        nextMessageId,
        request.signal,
      );
      if (request.signal.aborted) return;
      requests.value = list;
      if (list.length) {
        await selectRequest(list[0].id);
      }
    } catch (err) {
      if (!request.signal.aborted)
        error.value = errorMessage(err, "Failed to load LLM requests.");
    } finally {
      if (!request.signal.aborted) loading.value = false;
    }
  }

  async function selectRequest(requestId: string) {
    if (
      !open.value ||
      !requests.value.some((r) => r.id === requestId) ||
      (selectedRequestId.value === requestId && !error.value)
    )
      return;
    detailRequest?.abort();
    const request = new AbortController();
    detailRequest = request;
    selectedRequestId.value = requestId;
    selectedContext.value = null;
    contextLoading.value = true;
    error.value = "";
    try {
      const detail = await fetchLLMRequestContext(requestId, request.signal);
      if (!request.signal.aborted) selectedContext.value = detail;
    } catch (err) {
      if (!request.signal.aborted)
        error.value = errorMessage(err, "Failed to load request context.");
    } finally {
      if (!request.signal.aborted) contextLoading.value = false;
    }
  }

  function close() {
    listRequest?.abort();
    detailRequest?.abort();
    listRequest = detailRequest = undefined;
    sessionId.value =
      messageId.value =
      selectedRequestId.value =
      error.value =
        "";
    requests.value = [];
    selectedContext.value = null;
    contextLoading.value = loading.value = open.value = false;
  }

  // Pending inspection requests end with the component that started them.
  if (getCurrentScope()) onScopeDispose(close);

  return {
    open,
    sessionId,
    messageId,
    requests,
    selectedRequestId,
    selectedContext,
    loading,
    contextLoading,
    error,
    inspect,
    selectRequest,
    close,
  };
}

function errorMessage(err: unknown, fallback: string) {
  if (err && typeof err === "object" && "message" in err) {
    const msg = String((err as { message?: unknown }).message || "").trim();
    if (msg) return msg;
  }
  return fallback;
}
