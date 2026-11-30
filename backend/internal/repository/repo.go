package repository

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"PPI/internal/model"
)

type Repo struct {
	DB *sql.DB
}

func New(db *sql.DB) *Repo {
	return &Repo{DB: db}
}

func nullTime(t *time.Time) interface{} {
	if t == nil {
		return nil
	}
	return *t
}

func nullInt64(v *int64) interface{} {
	if v == nil {
		return nil
	}
	return *v
}

func nullString(v *string) interface{} {
	if v == nil {
		return nil
	}
	return *v
}

func scanJSON(raw []byte, dest *interface{}) {
	if len(raw) == 0 {
		*dest = nil
		return
	}
	var v interface{}
	if err := json.Unmarshal(raw, &v); err != nil {
		*dest = string(raw)
		return
	}
	*dest = v
}

type InspectionPDFChecklist struct {
	Items   []model.ChecklistItem
	Answers map[int]map[int64]string
	// Answers[day][checklist_item_id] = status
}

// --- Token blacklist ---

func (r *Repo) IsBlacklisted(jti string) (bool, error) {
	var exists bool
	err := r.DB.QueryRow(`SELECT EXISTS(SELECT 1 FROM token_blacklist WHERE jti=$1 AND expires_at > NOW())`, jti).Scan(&exists)
	return exists, err
}

func (r *Repo) BlacklistToken(jti string, exp time.Time) error {
	_, err := r.DB.Exec(`INSERT INTO token_blacklist (jti, expires_at) VALUES ($1,$2) ON CONFLICT (jti) DO NOTHING`, jti, exp)
	return err
}

func (r *Repo) GetRole(id int64) (*model.Role, error) {
	var role model.Role
	err := r.DB.QueryRow(`SELECT id, name, description FROM roles WHERE id=$1`, id).Scan(&role.ID, &role.Name, &role.Description)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &role, nil
}

func (r *Repo) GetRoleByName(name string) (*model.Role, error) {
	var role model.Role
	err := r.DB.QueryRow(
		`SELECT id, name, description FROM roles WHERE UPPER(name)=UPPER($1)`,
		name,
	).Scan(&role.ID, &role.Name, &role.Description)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &role, nil
}

func (r *Repo) loadAssignedRooms(userID int64) ([]int64, error) {
	rows, err := r.DB.Query(`SELECT room_id FROM user_assigned_rooms WHERE user_id=$1 ORDER BY room_id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (r *Repo) setAssignedRooms(tx *sql.Tx, userID int64, roomIDs []int64) error {
	if _, err := tx.Exec(`DELETE FROM user_assigned_rooms WHERE user_id=$1`, userID); err != nil {
		return err
	}
	for _, rid := range roomIDs {
		if _, err := tx.Exec(`INSERT INTO user_assigned_rooms (user_id, room_id) VALUES ($1,$2)`, userID, rid); err != nil {
			return err
		}
	}
	return nil
}

func (r *Repo) scanUser(row interface{ Scan(dest ...any) error }) (*model.User, error) {
	var u model.User
	err := row.Scan(&u.ID, &u.Name, &u.Email, &u.Title, &u.Nip, &u.PasswordHash, &u.RoleID, &u.Role, &u.Status, &u.CreatedAt, &u.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	ids, err := r.loadAssignedRooms(u.ID)
	if err != nil {
		return nil, err
	}
	u.AssignedRoomIDs = ids
	return &u, nil
}

const userSelect = `SELECT u.id, u.name, u.email, COALESCE(u.title,''), u.nip,u.password_hash, u.role_id, r.name, u.status, u.created_at, u.updated_at
FROM users u JOIN roles r ON r.id = u.role_id`

func (r *Repo) GetByID(id int64) (*model.User, error) {
	return r.scanUser(r.DB.QueryRow(userSelect+` WHERE u.id=$1`, id))
}

func (r *Repo) GetByEmail(email string) (*model.User, error) {
	return r.scanUser(r.DB.QueryRow(userSelect+` WHERE LOWER(u.email)=LOWER($1)`, email))
}

// GetByName returns the user matching a case-insensitive exact name.
func (r *Repo) GetByName(name string) (*model.User, error) {
	return r.scanUser(r.DB.QueryRow(
		userSelect+` WHERE LOWER(u.name)=LOWER($1) ORDER BY u.id LIMIT 1`,
		name,
	))
}

// GetPetugasByRoomID returns the ANGGOTA assigned to a room (lowest ID wins).
func (r *Repo) GetPetugasByRoomID(roomID int64) (*model.User, error) {
	return r.scanUser(r.DB.QueryRow(
		userSelect+`
		JOIN user_assigned_rooms uar ON uar.user_id = u.id
		WHERE uar.room_id=$1 AND UPPER(r.name)='ANGGOTA'
		ORDER BY u.id
		LIMIT 1`,
		roomID,
	))
}

func (r *Repo) ListUsers() ([]model.User, error) {
	rows, err := r.DB.Query(userSelect + ` ORDER BY u.name, u.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	users := make([]model.User, 0)
	for rows.Next() {
		user, err := r.scanUser(rows)
		if err != nil {
			return nil, err
		}
		if user != nil {
			users = append(users, *user)
		}
	}

	return users, rows.Err()
}

// --- Rooms ---

const roomSelect = `
SELECT
    r.id,
    r.name,
    r.code,
    r.room_type,
    r.description,
    r.created_at,
    r.updated_at
FROM rooms r`

const RoomWithActors = `
    SELECT
        r.id,
        r.name,
        r.code,
        r.room_type,
        r.description,
        r.created_at,
        r.updated_at,
        u.id,
        u.name,
        u.nip,
        u.title
    FROM rooms r
    LEFT JOIN (
        SELECT
            uar.room_id,
            u.id,
            u.name,
            u.nip,
            u.title
        FROM user_assigned_rooms uar
        JOIN users u
            ON u.id = uar.user_id
        JOIN roles ro
            ON ro.id = u.role_id
        WHERE ro.name = 'ANGGOTA'
    ) u
        ON u.room_id = r.id
	`

func (r *Repo) scanRoomWithActors(rows interface{ Scan(dest ...any) error }) (*model.Room, *model.User, error) {
	var room model.Room
	var user model.User

	var actorID sql.NullInt64
	var actorName, actorNIP, actorTitle sql.NullString

	err := rows.Scan(
		&room.ID,
		&room.Name,
		&room.Code,
		&room.RoomType,
		&room.Description,
		&room.CreatedAt,
		&room.UpdatedAt,
		&actorID,
		&actorName,
		&actorNIP,
		&actorTitle,
	)

	if err == sql.ErrNoRows {
		return nil, nil, nil
	}

	if err != nil {
		return nil, nil, err
	}

	if !actorID.Valid {
		return &room, nil, nil
	}

	user.ID = actorID.Int64
	user.Name = actorName.String
	user.Nip = actorNIP.String
	user.Title = actorTitle.String

	return &room, &user, nil
}

func (r *Repo) scanRoom(rows interface{ Scan(dest ...any) error }) (*model.Room, error) {
	var room model.Room

	err := rows.Scan(
		&room.ID,
		&room.Name,
		&room.Code,
		&room.RoomType,
		&room.Description,
		&room.CreatedAt,
		&room.UpdatedAt,
	)

	if err == sql.ErrNoRows {
		return nil, nil
	}

	if err != nil {
		return nil, err
	}

	return &room, nil
}

func (r *Repo) ListRooms(status, condition, q string, scopeIDs []int64) ([]model.Room, error) {
	var conds []string
	var args []interface{}
	n := 1
	if status != "" {
		conds = append(conds, fmt.Sprintf("r.status=$%d", n))
		args = append(args, status)
		n++
	}
	if condition != "" {
		conds = append(conds, fmt.Sprintf("r.condition=$%d", n))
		args = append(args, condition)
		n++
	}
	if q != "" {
		conds = append(conds, fmt.Sprintf("(LOWER(r.name) LIKE $%d OR LOWER(r.code) LIKE $%d)", n, n))
		args = append(args, "%"+strings.ToLower(q)+"%")
		n++
	}
	if scopeIDs != nil {
		if len(scopeIDs) == 0 {
			return []model.Room{}, nil
		}
		ph := make([]string, len(scopeIDs))
		for i, id := range scopeIDs {
			ph[i] = fmt.Sprintf("$%d", n)
			args = append(args, id)
			n++
		}
		conds = append(conds, "r.id IN ("+strings.Join(ph, ",")+")")
	}
	query := roomSelect
	if len(conds) > 0 {
		query += " WHERE " + strings.Join(conds, " AND ")
	}
	query += " ORDER BY r.id"
	rows, err := r.DB.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Room{}
	for rows.Next() {
		room, err := r.scanRoom(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *room)
	}
	return out, rows.Err()
}

func (r *Repo) ListRoomsWithActors(q string, scopeIDs []int64) ([]model.Room, error) {
	var conds []string
	var args []interface{}
	n := 1
	if q != "" {
		conds = append(
			conds,
			fmt.Sprintf(
				"(LOWER(r.name) LIKE $%d OR LOWER(r.code) LIKE $%d)",
				n, n,
			),
		)
		args = append(args, "%"+strings.ToLower(q)+"%")
		n++
	}
	if scopeIDs != nil {
		if len(scopeIDs) == 0 {
			return []model.Room{}, nil
		}

		placeholders := make([]string, len(scopeIDs))
		for i, id := range scopeIDs {
			placeholders[i] = fmt.Sprintf("$%d", n)
			args = append(args, id)
			n++
		}

		conds = append(
			conds,
			"r.id IN ("+strings.Join(placeholders, ",")+")",
		)
	}
	query := RoomWithActors
	if len(conds) > 0 {
		query += " WHERE " + strings.Join(conds, " AND ")
	}
	query += " ORDER BY r.id, u.name"
	rows, err := r.DB.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]model.Room, 0)
	roomIndexes := make(map[int64]int)
	for rows.Next() {
		room, actor, err := r.scanRoomWithActors(rows)
		if err != nil {
			return nil, err
		}

		if room == nil {
			continue
		}

		index, exists := roomIndexes[room.ID]

		if !exists {
			room.AssignedActors = make([]model.User, 0)
			out = append(out, *room)

			index = len(out) - 1
			roomIndexes[room.ID] = index
		}

		if actor != nil {
			out[index].AssignedActors = append(
				out[index].AssignedActors,
				*actor,
			)
		}
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	return out, nil
}

func (r *Repo) GetRoom(id int64) (*model.Room, error) {
	return r.scanRoom(r.DB.QueryRow(roomSelect+` WHERE r.id=$1`, id))
}

func (r *Repo) CreateRoom(room *model.Room) error {
	return r.DB.QueryRow(
		`INSERT INTO rooms (name, code, room_type, description)
		 VALUES ($1, $2, $3, $4)
		 RETURNING id, created_at, updated_at`,
		room.Name,
		room.Code,
		room.RoomType,
		room.Description,
	).Scan(&room.ID, &room.CreatedAt, &room.UpdatedAt)
}

func (r *Repo) GetInspectionPDFChecklist(inspectionID int64, roomType string, year int, month time.Month) (*InspectionPDFChecklist, error) {
	// Get checklist items for this room type.
	itemRows, err := r.DB.Query(`
		SELECT
			id,
			room_type,
			name,
			description,
			is_required,
			order_number,
			created_at,
			updated_at
		FROM checklist_items
		WHERE room_type = 'ALL'
		   OR room_type = $1
		ORDER BY order_number, id
	`, roomType)
	if err != nil {
		return nil, err
	}
	defer itemRows.Close()

	items := make([]model.ChecklistItem, 0)

	for itemRows.Next() {
		var item model.ChecklistItem
		if err := itemRows.Scan(
			&item.ID,
			&item.RoomType,
			&item.Name,
			&item.Description,
			&item.IsRequired,
			&item.OrderNumber,
			&item.CreatedAt,
			&item.UpdatedAt,
		); err != nil {
			return nil, err
		}

		items = append(items, item)
	}
	if err := itemRows.Err(); err != nil {
		return nil, err
	}
	// Get only actual inspection records.
	rows, err := r.DB.Query(`
		SELECT
			answer_date,
			checklist_item_id,
			status
		FROM inspection_checklist_items
		WHERE inspection_id = $1
		  AND answer_date >= $2
		  AND answer_date < $3
		ORDER BY answer_date, checklist_item_id
	`,
		inspectionID,
		time.Date(year, month, 1, 0, 0, 0, 0, time.UTC),
		time.Date(year, month+1, 1, 0, 0, 0, 0, time.UTC),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	answers := make(map[int]map[int64]string)

	for rows.Next() {
		var (
			answerDate      time.Time
			checklistItemID int64
			status          sql.NullString
		)

		if err := rows.Scan(
			&answerDate,
			&checklistItemID,
			&status,
		); err != nil {
			return nil, err
		}

		day := answerDate.Day()

		if answers[day] == nil {
			answers[day] = make(map[int64]string)
		}

		if status.Valid {
			answers[day][checklistItemID] = strings.ToUpper(
				strings.TrimSpace(status.String),
			)
		}
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	return &InspectionPDFChecklist{
		Items:   items,
		Answers: answers,
	}, nil
}

// Returns the KEPALA assigned to the room so reports name the room owner.
func (r *Repo) GetRoomKepala(roomID int64) (*model.User, error) {
	return r.scanUser(r.DB.QueryRow(
		userSelect+`
			JOIN user_assigned_rooms uar ON uar.user_id = u.id
			WHERE uar.room_id = $1 AND u.status = 'ACTIVE' AND r.name = 'KEPALA'
			ORDER BY u.id
			LIMIT 1`,
		roomID,
	))
}

// Returns the ANGGOTA (IPCLN) assigned to a room, if any.
func (r *Repo) GetRoomAnggota(roomID int64) (*model.User, error) {
	return r.scanUser(r.DB.QueryRow(
		userSelect+`
			JOIN user_assigned_rooms uar ON uar.user_id = u.id
			WHERE uar.room_id = $1 AND u.status = 'ACTIVE' AND r.name = 'ANGGOTA'
			ORDER BY u.id
			LIMIT 1`,
		roomID,
	))
}

func (r *Repo) GetKetua() (string, string, error) {
	var name, nip string

	err := r.DB.QueryRow(`
		SELECT u.name, u.nip
		FROM users u
		JOIN roles r ON r.id = u.role_id
		WHERE r.name = 'KEPALA'
		LIMIT 1
	`).Scan(&name, &nip)

	return name, nip, err
}

func (r *Repo) GetUserNIP(id int64) (string, error) {
	var nip string
	err := r.DB.QueryRow(`SELECT nip FROM users WHERE id = $1`, id).Scan(&nip)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return nip, err
}

func (r *Repo) ListChecklist(roomType string) ([]model.ChecklistItem, error) {
	q := `SELECT id, room_type, name, description, is_required, order_number, created_at, updated_at FROM checklist_items`
	args := []interface{}{}
	if roomType != "" {
		q += ` WHERE room_type='ALL' OR room_type=$1`
		args = append(args, roomType)
	}
	q += ` ORDER BY order_number, id`
	rows, err := r.DB.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.ChecklistItem{}
	for rows.Next() {
		var c model.ChecklistItem
		if err := rows.Scan(&c.ID, &c.RoomType, &c.Name, &c.Description, &c.IsRequired, &c.OrderNumber, &c.CreatedAt, &c.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (r *Repo) CreateAuditLog(userID *int64, action, entityType string, entityID *int64, oldValue, newValue interface{}, ipAddress string) error {
	var oldJSON, newJSON interface{}
	if oldValue != nil {
		value, err := json.Marshal(oldValue)
		if err != nil {
			return err
		}
		oldJSON = string(value)
	}
	if newValue != nil {
		value, err := json.Marshal(newValue)
		if err != nil {
			return err
		}
		newJSON = string(value)
	}

	_, err := r.DB.Exec(
		`INSERT INTO audit_logs (user_id, action, entity_type, entity_id, old_value, new_value, ip_address)
		 VALUES ($1,$2,$3,$4,$5::jsonb,$6::jsonb,$7)`,
		nullInt64(userID), action, entityType, nullInt64(entityID), oldJSON, newJSON, strings.TrimSpace(ipAddress),
	)
	return err
}

func (r *Repo) ListAuditLogs(limit int) ([]model.AuditLog, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}

	rows, err := r.DB.Query(`
		SELECT
			a.id,
			a.user_id,
			COALESCE(u.name, ''),
			a.action,
			a.entity_type,
			a.entity_id,
			COALESCE(t.name, ''),
			a.old_value,
			a.new_value,
			a.ip_address,
			a.created_at
		FROM audit_logs a
		LEFT JOIN users u ON u.id = a.user_id
		LEFT JOIN users t ON a.entity_type = 'user' AND t.id = a.entity_id
		ORDER BY a.created_at DESC, a.id DESC
		LIMIT $1
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	logs := make([]model.AuditLog, 0)
	for rows.Next() {
		var item model.AuditLog
		var userID sql.NullInt64
		var entityID sql.NullInt64
		var oldRaw, newRaw []byte

		if err := rows.Scan(
			&item.ID,
			&userID,
			&item.UserName,
			&item.Action,
			&item.EntityType,
			&entityID,
			&item.EntityName,
			&oldRaw,
			&newRaw,
			&item.IPAddress,
			&item.CreatedAt,
		); err != nil {
			return nil, err
		}

		if userID.Valid {
			value := userID.Int64
			item.UserID = &value
		}
		if entityID.Valid {
			value := entityID.Int64
			item.EntityID = &value
		}

		if len(oldRaw) > 0 {
			_ = json.Unmarshal(oldRaw, &item.OldValue)
		}
		if len(newRaw) > 0 {
			_ = json.Unmarshal(newRaw, &item.NewValue)
		}

		logs = append(logs, item)
	}

	return logs, rows.Err()
}

func (r *Repo) CreateChecklistItem(c *model.ChecklistItem) error {
	return r.DB.QueryRow(
		`INSERT INTO checklist_items (room_type, name, description, is_required, order_number)
		 VALUES ($1,$2,$3,$4,$5) RETURNING id, created_at, updated_at`,
		c.RoomType, c.Name, c.Description, c.IsRequired, c.OrderNumber,
	).Scan(&c.ID, &c.CreatedAt, &c.UpdatedAt)
}

// Replaces a user's room assignments.
func (r *Repo) ChangeAssignPersonRoom(user *model.User) error {
	if user == nil {
		return fmt.Errorf("user is required")
	}

	tx, err := r.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if err := r.setAssignedRooms(tx, user.ID, user.AssignedRoomIDs); err != nil {
		return err
	}

	return tx.Commit()
}

func (r *Repo) CreateUser(user *model.User, passwordHash string) error {
	tx, err := r.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	err = tx.QueryRow(
		`INSERT INTO users (name, email, title, nip, password_hash, role_id, status) VALUES ($1,$2,$3,$4,$5,$6,$7)
		 RETURNING id, created_at, updated_at`,
		user.Name, user.Email, user.Title, user.Nip, passwordHash, user.RoleID, user.Status,
	).Scan(&user.ID, &user.CreatedAt, &user.UpdatedAt)
	if err != nil {
		return err
	}
	if err := r.setAssignedRooms(tx, user.ID, user.AssignedRoomIDs); err != nil {
		return err
	}
	return tx.Commit()
}

// Updates a user's profile and, when passwordHash is not empty, their password.
func (r *Repo) UpdateUser(user *model.User, passwordHash string) error {
	tx, err := r.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.Exec(
		`UPDATE users
		    SET name = $2,
		        email = $3,
		        title = $4,
		        nip = $5,
		        role_id = $6,
		        status = $7,
		        password_hash = COALESCE(NULLIF($8, ''), password_hash),
		        updated_at = NOW()
		  WHERE id = $1`,
		user.ID, user.Name, user.Email, user.Title, user.Nip, user.RoleID, user.Status, passwordHash,
	); err != nil {
		return err
	}

	if err := r.setAssignedRooms(tx, user.ID, user.AssignedRoomIDs); err != nil {
		return err
	}

	return tx.Commit()
}
