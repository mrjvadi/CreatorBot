import type { ProviderKind } from '../../../agentProvidersApi'

export const KIND_TITLES: Record<ProviderKind, string> = {
  chat: 'Conversation',
  image: 'Making pictures',
  speech: 'Voice answers',
  transcribe: 'Voice to text',
  vision: 'Looking at pictures',
}

// What the test found, in words.
export const TEST_ERRORS: Record<string, string> = {
  auth: 'The key was not accepted.',
  busy: 'The service is busy or its limit is used up.',
  server: 'The service had an error.',
  timeout: 'The service took too long.',
  network: 'The address could not be reached.',
  refused: 'The service refused the request. Check the model name.',
  garbled: 'The service answered with something unreadable.',
}
