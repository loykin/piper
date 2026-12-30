import { z } from 'zod'

/** The rule the server has for every password that is set. */
export const newPassword = z.string().min(8, 'Password must be at least 8 characters.')
