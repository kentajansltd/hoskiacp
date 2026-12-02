// Logged-in user and CSRF token, shared by every page.
export const session = $state({ user: null, csrf: '', loaded: false });
