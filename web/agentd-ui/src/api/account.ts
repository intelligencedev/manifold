export interface CurrentUser {
  name?: string;
  email?: string;
  picture?: string;
}

// Manifold has one local owner and no account routes. Kept for the chat
// greeting until it stops asking (P02); never makes a request.
export async function fetchCurrentUser(): Promise<CurrentUser | null> {
  return null;
}
