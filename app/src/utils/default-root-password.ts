export function isDefaultRootPassword(
  username: string,
  password: string,
): boolean {
  return username.trim() === "root" && password.trim() === "chatnio123456";
}
