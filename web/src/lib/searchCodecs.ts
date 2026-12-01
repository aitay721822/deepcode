import { stringifySearchWith } from '@tanstack/react-router'

/** Query values stay the strings the address holds: the default reads them as JSON, and would write ?page="123". */
export const searchCodecs = {
  parseSearch: (search: string) => Object.fromEntries(new URLSearchParams(search)),
  stringifySearch: stringifySearchWith(String),
}
