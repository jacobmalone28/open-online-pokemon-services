package trade

type LinkTradeService struct {
	trades map[int]int // map of trainer ID to another trainer ID waiting
}


func (s *LinkTradeService) CreateTradeRequest(trainerID int, partnerID int) {
	s.trades[partnerID] = trainerID
}

func (s *LinkTradeService) TryFindTradePartner(trainerID int) (partnerID int, found bool) {
	partnerID, found = s.trades[trainerID]
	if found {
		delete(s.trades, trainerID) // remove the partner from the waiting list
		return partnerID, true
	}

	// if no partner is waiting, add this trainer to the waiting list
	s.trades[trainerID] = trainerID
	return 0, false
}