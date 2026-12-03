package framework

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

type DB struct {
	sql *sql.DB
	dsn string
}

func ConnectPostgres(dsn string) (*DB, error) {
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, err
	}
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &DB{sql: db, dsn: dsn}, nil
}

func (db *DB) Close() error {
	return db.sql.Close()
}

func (db *DB) SQL() *sql.DB {
	return db.sql
}

func (db *DB) DSN() string {
	return db.dsn
}

func (db *DB) Table(name string) *QueryBuilder {
	return &QueryBuilder{db: db.sql, table: name, limit: -1}
}

func (db *DB) Exec(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return db.sql.ExecContext(ctx, query, args...)
}

// ErrUnsafeMutation is returned when Update or Delete is called without a
// WHERE clause. Call AllowAll explicitly for an intentional full-table change.
var ErrUnsafeMutation = errors.New("unsafe mutation without WHERE; call AllowAll to confirm")

type QueryBuilder struct {
	db       *sql.DB
	table    string
	selects  []string
	wheres   []string
	orders   []string
	args     []any
	limit    int
	offset   int
	allowAll bool
}

func (q *QueryBuilder) Select(cols ...string) *QueryBuilder {
	q.selects = cols
	return q
}

func (q *QueryBuilder) Where(cond string, args ...any) *QueryBuilder {
	q.wheres = append(q.wheres, cond)
	q.args = append(q.args, args...)
	return q
}

func (q *QueryBuilder) OrderBy(expr string) *QueryBuilder {
	q.orders = append(q.orders, expr)
	return q
}

func (q *QueryBuilder) Limit(n int) *QueryBuilder {
	q.limit = n
	return q
}

func (q *QueryBuilder) Offset(n int) *QueryBuilder {
	q.offset = n
	return q
}

// AllowAll explicitly permits Update or Delete without a WHERE clause.
func (q *QueryBuilder) AllowAll() *QueryBuilder {
	q.allowAll = true
	return q
}

func (q *QueryBuilder) Get(ctx context.Context, dst any) error {
	if err := validateSQLIdentifier(q.table); err != nil {
		return err
	}
	query, args := q.buildSelect()
	rows, err := q.db.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	return scanAll(rows, dst)
}

// First selects a single row. It returns sql.ErrNoRows when nothing matches.
// Like every builder method it mutates the builder: after First the limit
// stays 1, so do not reuse the builder for other queries.
func (q *QueryBuilder) First(ctx context.Context, dst any) error {
	if err := validateSQLIdentifier(q.table); err != nil {
		return err
	}
	q.limit = 1
	query, args := q.buildSelect()
	rows, err := q.db.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return err
		}
		return sql.ErrNoRows
	}
	return scanCurrent(rows, dst)
}

func (q *QueryBuilder) Insert(ctx context.Context, model any) error {
	if err := validateSQLIdentifier(q.table); err != nil {
		return err
	}
	cols, vals, err := columnsAndValues(model)
	if err != nil {
		return err
	}
	if len(cols) == 0 {
		return errors.New("insert model has no database columns")
	}
	placeholders := make([]string, len(cols))
	for i := range cols {
		placeholders[i] = fmt.Sprintf("$%d", i+1)
	}
	query := fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)", q.table, strings.Join(cols, ", "), strings.Join(placeholders, ", "))
	_, err = q.db.ExecContext(ctx, query, vals...)
	return err
}

func (q *QueryBuilder) Update(ctx context.Context, values map[string]any) error {
	if err := validateSQLIdentifier(q.table); err != nil {
		return err
	}
	if len(q.wheres) == 0 && !q.allowAll {
		return ErrUnsafeMutation
	}
	if len(values) == 0 {
		return errors.New("update values are empty")
	}

	columns := make([]string, 0, len(values))
	for col := range values {
		if err := validateSQLIdentifier(col); err != nil {
			return err
		}
		columns = append(columns, col)
	}
	sort.Strings(columns)

	sets := make([]string, 0, len(values))
	args := make([]any, 0, len(values)+len(q.args))
	for _, col := range columns {
		sets = append(sets, fmt.Sprintf("%s = ?", col))
		args = append(args, values[col])
	}

	query := fmt.Sprintf("UPDATE %s SET %s", q.table, strings.Join(sets, ", "))
	if len(q.wheres) > 0 {
		query += " WHERE " + strings.Join(q.wheres, " AND ")
	}
	args = append(args, q.args...)
	query = bindPlaceholders(query)
	_, err := q.db.ExecContext(ctx, query, args...)
	return err
}

func (q *QueryBuilder) Delete(ctx context.Context) error {
	if err := validateSQLIdentifier(q.table); err != nil {
		return err
	}
	if len(q.wheres) == 0 && !q.allowAll {
		return ErrUnsafeMutation
	}
	query := fmt.Sprintf("DELETE FROM %s", q.table)
	if len(q.wheres) > 0 {
		query += " WHERE " + strings.Join(q.wheres, " AND ")
	}
	_, err := q.db.ExecContext(ctx, bindPlaceholders(query), q.args...)
	return err
}

func (q *QueryBuilder) buildSelect() (string, []any) {
	cols := "*"
	if len(q.selects) > 0 {
		cols = strings.Join(q.selects, ", ")
	}

	query := fmt.Sprintf("SELECT %s FROM %s", cols, q.table)
	if len(q.wheres) > 0 {
		query += " WHERE " + strings.Join(q.wheres, " AND ")
	}
	if len(q.orders) > 0 {
		query += " ORDER BY " + strings.Join(q.orders, ", ")
	}
	if q.limit >= 0 {
		query += fmt.Sprintf(" LIMIT %d", q.limit)
	}
	if q.offset > 0 {
		query += fmt.Sprintf(" OFFSET %d", q.offset)
	}
	return bindPlaceholders(query), q.args
}

func columnsAndValues(model any) ([]string, []any, error) {
	v := reflect.ValueOf(model)
	if !v.IsValid() {
		return nil, nil, errors.New("insert model is nil")
	}
	for v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return nil, nil, errors.New("insert model is a nil pointer")
		}
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return nil, nil, fmt.Errorf("insert model must be a struct, got %T", model)
	}

	t := v.Type()
	cols := make([]string, 0, t.NumField())
	vals := make([]any, 0, t.NumField())
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		col, options := parseDBTag(f.Tag.Get("db"))
		if col == "" || col == "-" {
			continue
		}
		if err := validateSQLIdentifier(col); err != nil {
			return nil, nil, err
		}
		fieldValue := v.Field(i)
		if !fieldValue.CanInterface() {
			continue
		}
		if options["omitempty"] && fieldValue.IsZero() {
			continue
		}
		cols = append(cols, col)
		vals = append(vals, fieldValue.Interface())
	}

	return cols, vals, nil
}

func parseDBTag(tag string) (string, map[string]bool) {
	parts := strings.Split(tag, ",")
	name := strings.TrimSpace(parts[0])
	options := make(map[string]bool, len(parts)-1)
	for _, option := range parts[1:] {
		option = strings.TrimSpace(option)
		if option != "" {
			options[option] = true
		}
	}
	return name, options
}

// scanCurrent scans the current row of rows into a struct pointer, mapping
// result columns to struct fields by db tag (same rules as scanAll).
func scanCurrent(rows *sql.Rows, dst any) error {
	v := reflect.Indirect(reflect.ValueOf(dst))
	cols, err := rows.Columns()
	if err != nil {
		return err
	}
	fields := dbFieldsByColumns(v, cols)
	values, ptrs := rawScanTargets(len(cols))
	if err := rows.Scan(ptrs...); err != nil {
		return err
	}
	return assignScannedValues(v, fields, values)
}

func scanAll(rows *sql.Rows, dst any) error {
	slice := reflect.Indirect(reflect.ValueOf(dst))
	elemType := slice.Type().Elem()
	cols, err := rows.Columns()
	if err != nil {
		return err
	}

	for rows.Next() {
		elem := reflect.New(elemType).Elem()
		fields := dbFieldsByColumns(elem, cols)
		values, ptrs := rawScanTargets(len(cols))
		if err := rows.Scan(ptrs...); err != nil {
			return err
		}
		if err := assignScannedValues(elem, fields, values); err != nil {
			return err
		}
		slice.Set(reflect.Append(slice, elem))
	}
	return rows.Err()
}

func rawScanTargets(n int) ([]any, []any) {
	values := make([]any, n)
	ptrs := make([]any, n)
	for i := range values {
		ptrs[i] = &values[i]
	}
	return values, ptrs
}

func dbFieldsByColumns(v reflect.Value, cols []string) []int {
	fields := make([]int, len(cols))
	for i := range fields {
		fields[i] = -1
	}

	for i, col := range cols {
		for j := 0; j < v.NumField(); j++ {
			field := v.Field(j)
			structField := v.Type().Field(j)
			if !field.CanSet() {
				continue
			}
			tag, _ := parseDBTag(structField.Tag.Get("db"))
			if tag == "-" {
				continue
			}
			if tag == col || (tag == "" && strings.EqualFold(structField.Name, col)) {
				fields[i] = j
				break
			}
		}
	}
	return fields
}

func assignScannedValues(v reflect.Value, fields []int, values []any) error {
	for i, fieldIndex := range fields {
		if fieldIndex < 0 || fieldIndex >= v.NumField() {
			continue
		}
		if i >= len(values) {
			break
		}
		if err := assignScannedValue(v.Field(fieldIndex), values[i]); err != nil {
			name := v.Type().Field(fieldIndex).Name
			return fmt.Errorf("scan field %s: %w", name, err)
		}
	}
	return nil
}

func assignScannedValue(field reflect.Value, value any) error {
	if !field.CanSet() {
		return nil
	}
	if field.CanAddr() {
		if scanner, ok := field.Addr().Interface().(sql.Scanner); ok {
			return scanner.Scan(value)
		}
	}
	if value == nil {
		field.Set(reflect.Zero(field.Type()))
		return nil
	}
	if field.Kind() == reflect.Pointer {
		elem := reflect.New(field.Type().Elem())
		if scanner, ok := elem.Interface().(sql.Scanner); ok {
			if err := scanner.Scan(value); err != nil {
				return err
			}
			field.Set(elem)
			return nil
		}
		if err := assignScannedValue(elem.Elem(), value); err != nil {
			return err
		}
		field.Set(elem)
		return nil
	}
	if valueBytes, ok := value.([]byte); ok {
		value = string(valueBytes)
	}
	if valueTime, ok := value.(time.Time); ok && field.Type() == reflect.TypeOf(time.Time{}) {
		field.Set(reflect.ValueOf(valueTime))
		return nil
	}

	val := reflect.ValueOf(value)
	if val.IsValid() && val.Type().AssignableTo(field.Type()) {
		field.Set(val)
		return nil
	}
	if val.IsValid() && val.Type().ConvertibleTo(field.Type()) {
		field.Set(val.Convert(field.Type()))
		return nil
	}

	s := fmt.Sprint(value)
	switch field.Kind() {
	case reflect.String:
		field.SetString(s)
		return nil
	case reflect.Bool:
		b, err := strconv.ParseBool(s)
		if err != nil {
			return err
		}
		field.SetBool(b)
		return nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if field.Type() == reflect.TypeOf(time.Duration(0)) {
			d, err := time.ParseDuration(s)
			if err != nil {
				return err
			}
			field.SetInt(int64(d))
			return nil
		}
		n, err := strconv.ParseInt(s, 10, field.Type().Bits())
		if err != nil {
			return err
		}
		field.SetInt(n)
		return nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		n, err := strconv.ParseUint(s, 10, field.Type().Bits())
		if err != nil {
			return err
		}
		field.SetUint(n)
		return nil
	case reflect.Float32, reflect.Float64:
		n, err := strconv.ParseFloat(s, field.Type().Bits())
		if err != nil {
			return err
		}
		field.SetFloat(n)
		return nil
	case reflect.Slice:
		if field.Type().Elem().Kind() == reflect.Uint8 {
			field.SetBytes([]byte(s))
			return nil
		}
	}
	return fmt.Errorf("cannot assign database value %T to %s", value, field.Type())
}

var sqlIdentifierPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)?$`)

func validateSQLIdentifier(identifier string) error {
	if !sqlIdentifierPattern.MatchString(identifier) {
		return fmt.Errorf("invalid SQL identifier %q", identifier)
	}
	return nil
}

// bindPlaceholders rewrites ? placeholders into PostgreSQL $N form.
// Question marks inside quoted strings/identifiers, comments and
// dollar-quoted blocks are left untouched.
func bindPlaceholders(query string) string {
	var b strings.Builder
	n := 1
	for i := 0; i < len(query); i++ {
		ch := query[i]
		switch ch {
		case '\'':
			// Copy the whole single-quoted literal, honoring '' escapes.
			b.WriteByte(ch)
			for i++; i < len(query); i++ {
				b.WriteByte(query[i])
				if query[i] == '\'' {
					if i+1 < len(query) && query[i+1] == '\'' {
						b.WriteByte(query[i+1])
						i++
						continue
					}
					break
				}
			}
		case '"':
			// Copy the whole quoted identifier, honoring "" escapes.
			b.WriteByte(ch)
			for i++; i < len(query); i++ {
				b.WriteByte(query[i])
				if query[i] == '"' {
					if i+1 < len(query) && query[i+1] == '"' {
						b.WriteByte(query[i+1])
						i++
						continue
					}
					break
				}
			}
		case '-':
			// Copy line comments as is.
			if i+1 < len(query) && query[i+1] == '-' {
				for ; i < len(query) && query[i] != '\n'; i++ {
					b.WriteByte(query[i])
				}
				if i < len(query) {
					b.WriteByte(query[i])
				}
				continue
			}
			b.WriteByte(ch)
		case '/':
			if i+1 < len(query) && query[i+1] == '*' {
				end := strings.Index(query[i+2:], "*/")
				if end < 0 {
					b.WriteString(query[i:])
					return b.String()
				}
				end += i + 4
				b.WriteString(query[i:end])
				i = end - 1
				continue
			}
			b.WriteByte(ch)
		case '$':
			if tag, end, ok := dollarQuoteTag(query, i); ok {
				b.WriteString(tag)
				bodyStart := end + 1
				closeAt := strings.Index(query[bodyStart:], tag)
				if closeAt < 0 {
					b.WriteString(query[bodyStart:])
					return b.String()
				}
				closeAt += bodyStart
				b.WriteString(query[bodyStart : closeAt+len(tag)])
				i = closeAt + len(tag) - 1
				continue
			}
			b.WriteByte(ch)
		case '?':
			b.WriteString(fmt.Sprintf("$%d", n))
			n++
		default:
			b.WriteByte(ch)
		}
	}
	return b.String()
}

func dollarQuoteTag(query string, start int) (tag string, end int, ok bool) {
	if start >= len(query) || query[start] != '$' {
		return "", 0, false
	}
	j := start + 1
	for j < len(query) {
		ch := query[j]
		if ch == '$' {
			return query[start : j+1], j, true
		}
		if !(ch == '_' || ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9') {
			return "", 0, false
		}
		j++
	}
	return "", 0, false
}
