package models

// UseChatGPTAt points the login and the models at a test's server.
func (s *Service) UseChatGPTAt(url string) {
	s.chatgpt.TokenURL, s.chatgptBaseURL = url+"/token", url
}
