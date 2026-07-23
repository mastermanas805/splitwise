package main

import (
	"fmt"
	"sync"
)

type User struct {
	id   int
	name string
}

type Transaction struct {
	id     int
	amount int
	userID int
}

type Expense struct {
	amount       int
	name         string
	paidBy       int
	transactions []Transaction
}

type Settlement struct {
	from   int
	to     int
	amount int
}

type Group struct {
	mu          sync.RWMutex
	id          int
	users       []int
	expenses    []Expense
	settlements []Settlement
	settled     map[TransactionPair]int
}

type SplitWiseGroup interface {
	LogExpense(expense Expense) error
	GetExpenses() []Expense
	GetSettlements() []Settlement
	ReconcileSettlement()
	Settle(from int, to int, amount int)
	AddUser(userID int)
	GetUsers() []int
}

var _ SplitWiseGroup = (*Group)(nil)

func (g *Group) LogExpense(expense Expense) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.expenses = append(g.expenses, expense)
	g.reconcileSettlementLocked()
	return nil
}

func (g *Group) GetExpenses() []Expense {
	g.mu.RLock()
	defer g.mu.RUnlock()
	out := make([]Expense, len(g.expenses))
	copy(out, g.expenses)
	return out
}

func (g *Group) GetSettlements() []Settlement {
	g.mu.RLock()
	defer g.mu.RUnlock()
	out := make([]Settlement, len(g.settlements))
	copy(out, g.settlements)
	return out
}

func (g *Group) AddUser(userID int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.users = append(g.users, userID)
}

func (g *Group) GetUsers() []int {
	g.mu.RLock()
	defer g.mu.RUnlock()
	out := make([]int, len(g.users))
	copy(out, g.users)
	return out
}

type TransactionPair struct {
	from int
	to   int
}

func (g *Group) ReconcileSettlement() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.reconcileSettlementLocked()
}

func (g *Group) reconcileSettlementLocked() {
	rawTotals := make(map[TransactionPair]int)
	for _, expense := range g.expenses {
		from := expense.paidBy
		for _, transaction := range expense.transactions {
			pair := TransactionPair{
				from: from,
				to:   transaction.userID,
			}
			rawTotals[pair] += transaction.amount
		}
	}

	var settlements []Settlement
	for pair, total := range rawTotals {
		remaining := total - g.settled[pair]
		if remaining <= 0 {
			continue
		}
		settlements = append(settlements, Settlement{
			from:   pair.from,
			to:     pair.to,
			amount: remaining,
		})
	}

	g.settlements = settlements
}

func (g *Group) Settle(from int, to int, amount int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.settled == nil {
		g.settled = make(map[TransactionPair]int)
	}
	g.settled[TransactionPair{from: from, to: to}] += amount
	g.reconcileSettlementLocked()
}

type SplitWise struct {
	mu     sync.RWMutex
	groups []*Group
	users  []User
}

func (s *SplitWise) AddUser(id int, name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.users = append(s.users, User{
		id:   id,
		name: name,
	})
}

func (s *SplitWise) AddGroup(group *Group) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.groups = append(s.groups, group)
}

func (s *SplitWise) GetGroup(groupId int) (*Group, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, group := range s.groups {
		if group.id == groupId {
			return group, nil
		}
	}
	return nil, fmt.Errorf("group not found")
}

func (s *SplitWise) LogExpense(groupID int, expense Expense) error {
	group, err := s.GetGroup(groupID)
	if err != nil {
		return err
	}
	return group.LogExpense(expense)
}

func (s *SplitWise) Settle(groupID int, from int, to int, amount int) error {
	group, err := s.GetGroup(groupID)
	if err != nil {
		return err
	}
	group.Settle(from, to, amount)
	return nil
}

type SplitWiseHandler struct {
	splitWise *SplitWise
}

func NewSplitWiseHandler() *SplitWiseHandler {
	return &SplitWiseHandler{splitWise: &SplitWise{}}
}

func (h *SplitWiseHandler) AddUser(id int, name string) {
	h.splitWise.AddUser(id, name)
}

func (h *SplitWiseHandler) CreateGroup(id int) *Group {
	group := &Group{id: id}
	h.splitWise.AddGroup(group)
	return group
}

func (h *SplitWiseHandler) LogExpense(groupID int, expense Expense) error {
	return h.splitWise.LogExpense(groupID, expense)
}

func (h *SplitWiseHandler) Settle(groupID, from, to, amount int) error {
	return h.splitWise.Settle(groupID, from, to, amount)
}

func (h *SplitWiseHandler) GetSettlements(groupID int) ([]Settlement, error) {
	group, err := h.splitWise.GetGroup(groupID)
	if err != nil {
		return nil, err
	}
	return group.GetSettlements(), nil
}

func main() {
	handler := NewSplitWiseHandler()
	handler.AddUser(1, "Alice")
	handler.AddUser(2, "Bob")
	handler.AddUser(3, "Charlie")

	group := handler.CreateGroup(1)
	group.AddUser(1)
	group.AddUser(2)
	group.AddUser(3)

	handler.LogExpense(1, Expense{
		amount: 300,
		name:   "Dinner",
		paidBy: 1,
		transactions: []Transaction{
			{id: 1, amount: 100, userID: 2},
			{id: 2, amount: 100, userID: 3},
		},
	})

	settlements, _ := handler.GetSettlements(1)
	fmt.Println("Before settle:")
	for _, st := range settlements {
		fmt.Printf("  user %d owes user %d: %d\n", st.from, st.to, st.amount)
	}

	handler.Settle(1, 1, 2, 100)

	settlements, _ = handler.GetSettlements(1)
	fmt.Println("After First settle:")
	for _, st := range settlements {
		fmt.Printf("  user %d owes user %d: %d\n", st.from, st.to, st.amount)
	}

	// Concurrent load to exercise the locking (run with `go run -race main.go`).
	var wg sync.WaitGroup
	for i := range 50 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			handler.LogExpense(1, Expense{
				amount:       10,
				name:         "concurrent-expense",
				paidBy:       1,
				transactions: []Transaction{{id: i, amount: 10, userID: 2}},
			})
			handler.GetSettlements(1)
		}(i)
	}
	wg.Wait()

	settlements, _ = handler.GetSettlements(1)
	fmt.Println("After Second settle:")
	for _, st := range settlements {
		fmt.Printf("  user %d owes user %d: %d\n", st.from, st.to, st.amount)
	}
	fmt.Println("concurrent load complete")
}
