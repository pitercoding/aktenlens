import { useQuery } from "@tanstack/react-query";
import { getMe } from "@/lib/api/account";
import { ME_KEY } from "@/lib/query-client";

/** useMe is the signed-in account. Every caller shares one cached request. */
export function useMe() {
  return useQuery({ queryKey: ME_KEY, queryFn: ({ signal }) => getMe(signal) });
}
