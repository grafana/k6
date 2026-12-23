package csv

import (
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"

	"gopkg.in/guregu/null.v3"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewReaderFrom(t *testing.T) {
	t.Parallel()

	t.Run("instantiating a new reader with a nil io.Reader should fail", func(t *testing.T) {
		t.Parallel()

		_, err := NewReaderFrom(nil, options{})
		require.Error(t, err)
	})

	t.Run("instantiating a new reader with the fromLine option less than 0 should fail", func(t *testing.T) {
		t.Parallel()

		_, err := NewReaderFrom(
			strings.NewReader("lastname,firstname,composer,born,died,dates\n"),
			options{FromLine: null.NewInt(-1, true)},
		)
		require.Error(t, err)
	})

	t.Run("instantiating a new reader with the toLine option less than 0 should fail", func(t *testing.T) {
		t.Parallel()

		_, err := NewReaderFrom(
			strings.NewReader("lastname,firstname,composer,born,died,dates\n"),
			options{ToLine: null.NewInt(-1, true)},
		)
		require.Error(t, err)
	})

	t.Run("instantiating a new reader with fromLine greater or equal to toLine should fail", func(t *testing.T) {
		t.Parallel()

		_, err := NewReaderFrom(
			strings.NewReader("lastname,firstname,composer,born,died,dates\n"),
			options{FromLine: null.NewInt(4, true), ToLine: null.NewInt(1, true)},
		)
		require.Error(t, err)
	})

	t.Run("instantiating a new reader with asObjects option enabled and skipFirstLine option enabled should fail", func(t *testing.T) {
		t.Parallel()

		_, err := NewReaderFrom(
			strings.NewReader("lastname,firstname,composer,born,died,dates\n"),
			options{AsObjects: null.NewBool(true, true), SkipFirstLine: true},
		)
		require.Error(t, err)
	})

	t.Run("instantiating a new reader with asObjects option enabled and fromLine option set to a value greater than 0 should fail", func(t *testing.T) {
		t.Parallel()

		_, err := NewReaderFrom(
			strings.NewReader("lastname,firstname,composer,born,died,dates\n"),
			options{AsObjects: null.NewBool(true, true), FromLine: null.NewInt(1, true)},
		)
		require.Error(t, err)
	})

	t.Run("instantiating a new reader with asObjects option enabled and compatible options should succeed", func(t *testing.T) {
		t.Parallel()

		r, err := NewReaderFrom(
			strings.NewReader("lastname,firstname,composer,born,died,dates\n"),
			options{AsObjects: null.NewBool(true, true)},
		)
		require.NoError(t, err)
		assert.NotNil(t, r.columnNames)
		assert.Equal(t, []string{"lastname", "firstname", "composer", "born", "died", "dates"}, r.columnNames)
		assert.Equal(t, int64(1), r.currentLine.Load())
	})

	t.Run("skipFirstLine option skips first line and succeeds", func(t *testing.T) {
		t.Parallel()

		const csvTestData = "lastname,firstname,composer,born,died,dates\n" +
			"Scarlatti,Domenico,Domenico Scarlatti,1685,1757,1685–1757\n"

		r, err := NewReaderFrom(
			strings.NewReader(csvTestData),
			options{SkipFirstLine: true},
		)
		require.NoError(t, err)

		records, err := r.csv.Read()
		require.NoError(t, err)
		assert.Equal(t, []string{"Scarlatti", "Domenico", "Domenico Scarlatti", "1685", "1757", "1685–1757"}, records)
	})

	t.Run("fromLine option move reading head forward and succeeds", func(t *testing.T) {
		t.Parallel()

		const csvTestData = "lastname,firstname,composer,born,died,dates\n" +
			"Scarlatti,Domenico,Domenico Scarlatti,1685,1757,1685–1757\n" +
			"Dorman,Avner,Avner Dorman,1975,,1975–\n" +
			"Still,William Grant,William Grant Still,1895,1978,1895–1978\n"

		r, err := NewReaderFrom(
			strings.NewReader(csvTestData),
			options{FromLine: null.NewInt(2, true)},
		)
		require.NoError(t, err)

		records, err := r.csv.Read()
		require.NoError(t, err)
		assert.Equal(t, []string{"Dorman", "Avner", "Avner Dorman", "1975", "", "1975–"}, records)
	})

	t.Run("fromLine option supersedes skipFirstLine option and succeeds", func(t *testing.T) {
		t.Parallel()

		const csvTestData = "lastname,firstname,composer,born,died,dates\n" +
			"Scarlatti,Domenico,Domenico Scarlatti,1685,1757,1685–1757\n" +
			"Dorman,Avner,Avner Dorman,1975,,1975–\n" +
			"Still,William Grant,William Grant Still,1895,1978,1895–1978\n"

		r, err := NewReaderFrom(
			strings.NewReader(csvTestData),
			options{SkipFirstLine: true, FromLine: null.NewInt(2, true)},
		)
		require.NoError(t, err)

		records, err := r.csv.Read()
		require.NoError(t, err)
		assert.Equal(t, []string{"Dorman", "Avner", "Avner Dorman", "1975", "", "1975–"}, records)
	})
}

func TestReader_Read(t *testing.T) {
	t.Parallel()

	t.Run("default behavior should return all lines as slices of strings and succeed", func(t *testing.T) {
		t.Parallel()

		const csvTestData = "lastname,firstname,composer,born,died,dates\n" +
			"Scarlatti,Domenico,Domenico Scarlatti,1685,1757,1685–1757\n"

		r, err := NewReaderFrom(
			strings.NewReader(csvTestData),
			options{},
		)
		require.NoError(t, err)

		// Parsing gotHeader should succeed
		gotHeader, err := r.Read()
		require.NoError(t, err)
		assert.Equal(t, []string{"lastname", "firstname", "composer", "born", "died", "dates"}, gotHeader)

		// Parsing first line should succeed
		gotFirstLine, err := r.Read()
		require.NoError(t, err)
		assert.Equal(t, []string{"Scarlatti", "Domenico", "Domenico Scarlatti", "1685", "1757", "1685–1757"}, gotFirstLine)

		// As we've reached EOF, we should get EOF
		_, err = r.Read()
		require.Error(t, err)
		require.ErrorIs(t, err, io.EOF)
	})

	t.Run("asObjects option should lead to lines being returned as maps and succeed", func(t *testing.T) {
		t.Parallel()

		const csvTestData = "lastname,firstname,composer,born,died,dates\n" +
			"Scarlatti,Domenico,Domenico Scarlatti,1685,1757,1685–1757\n"

		r, err := NewReaderFrom(
			strings.NewReader(csvTestData),
			options{AsObjects: null.NewBool(true, true)},
		)
		require.NoError(t, err)

		// AsObjects line, if present should be ignored and records should be returned as maps
		firstRecord, err := r.Read()
		require.NoError(t, err)
		assert.Equal(t, map[string]string{
			"lastname":  "Scarlatti",
			"firstname": "Domenico",
			"composer":  "Domenico Scarlatti",
			"born":      "1685",
			"died":      "1757",
			"dates":     "1685–1757",
		}, firstRecord)

		// As we've reached EOF, we should get EOF
		_, err = r.Read()
		require.Error(t, err)
		require.ErrorIs(t, err, io.EOF)
	})

	t.Run("toLine option returns EOF when toLine option is reached and succeeds", func(t *testing.T) {
		t.Parallel()

		const csvTestData = "lastname,firstname,composer,born,died,dates\n" +
			"Scarlatti,Domenico,Domenico Scarlatti,1685,1757,1685–1757\n" +
			"Dorman,Avner,Avner Dorman,1975,,1975–\n" +
			"Still,William Grant,William Grant Still,1895,1978,1895–1978\n"

		r, err := NewReaderFrom(
			strings.NewReader(csvTestData),
			options{ToLine: null.NewInt(2, true)},
		)
		require.NoError(t, err)

		// Parsing header should succeed
		_, err = r.Read()
		require.NoError(t, err)

		// Parsing first line should succeed
		_, err = r.Read()
		require.NoError(t, err)

		// Parsing second line should succeed
		_, err = r.Read()
		require.NoError(t, err)

		// As we've reached `toLine`, we should get EOF
		_, err = r.Read()
		require.Error(t, err)
		require.ErrorIs(t, err, io.EOF)
	})
}

func TestValidateOptions(t *testing.T) {
	t.Parallel()

	t.Run("validateOptions with asObjects and skipFirstLine should fail", func(t *testing.T) {
		t.Parallel()

		err := validateOptions(options{AsObjects: null.NewBool(true, true), SkipFirstLine: true})
		require.Error(t, err)
	})

	t.Run("validateOptions with asObjects and fromLine greater than 0 should fail", func(t *testing.T) {
		t.Parallel()

		err := validateOptions(options{AsObjects: null.NewBool(true, true), FromLine: null.NewInt(1, true)})
		require.Error(t, err)
	})

	t.Run("validateOptions with fromLine less than 0 should fail", func(t *testing.T) {
		t.Parallel()

		err := validateOptions(options{FromLine: null.NewInt(-1, true)})
		require.Error(t, err)
	})

	t.Run("validateOptions with toLine less than 0 should fail", func(t *testing.T) {
		t.Parallel()

		err := validateOptions(options{ToLine: null.NewInt(-1, true)})
		require.Error(t, err)
	})

	t.Run("validateOptions with fromLine greater than toLine should fail", func(t *testing.T) {
		t.Parallel()

		err := validateOptions(options{FromLine: null.NewInt(2, true), ToLine: null.NewInt(1, true)})
		require.Error(t, err)
	})

	t.Run("validateOptions with compatible options should succeed", func(t *testing.T) {
		t.Parallel()

		err := validateOptions(options{})
		require.NoError(t, err)
	})
}

// errOnceReader returns data, if any, together with err on the first Read
// and io.EOF afterwards.
type errOnceReader struct {
	data string
	err  error
	used bool
}

func (r *errOnceReader) Read(p []byte) (int, error) {
	if r.used {
		return 0, io.EOF
	}
	r.used = true

	return copy(p, r.data), r.err
}

func TestNewReaderFrom_UTF8BOM(t *testing.T) {
	t.Parallel()

	const (
		bom    = "\xEF\xBB\xBF"
		plain  = "username,password\nalice,pw1\n"
		quoted = "\"user,name\",password\n1,2\n"
	)

	var (
		errSentinel = errors.New("sentinel")
		asObjects   = options{AsObjects: null.NewBool(true, true)}
		header      = []string{"username", "password"}
		alice       = []string{"alice", "pw1"}
		aliceMap    = map[string]string{"username": "alice", "password": "pw1"}
	)

	tests := []struct {
		name    string
		input   io.Reader
		opts    options
		newErr  error    // expected error from NewReaderFrom
		columns []string // expected column names, when set
		want    []any    // expected successive Read results
		readErr error    // expected error from the Read following want
	}{
		{
			name: "bom is skipped", input: strings.NewReader(bom + plain),
			want: []any{header, alice}, readErr: io.EOF,
		},
		{
			name:  "bom is skipped when data and EOF are returned together",
			input: iotest.DataErrReader(strings.NewReader(bom + plain)),
			want:  []any{header, alice}, readErr: io.EOF,
		},
		{
			name: "bom is not part of the column names with asObjects", input: strings.NewReader(bom + plain),
			opts: asObjects, columns: header, want: []any{aliceMap}, readErr: io.EOF,
		},
		{
			name: "bom is skipped with skipFirstLine", input: strings.NewReader(bom + plain),
			opts: options{SkipFirstLine: true}, want: []any{alice}, readErr: io.EOF,
		},
		{
			name: "bom is skipped with fromLine", input: strings.NewReader(bom + plain),
			opts: options{FromLine: null.NewInt(1, true)}, want: []any{alice}, readErr: io.EOF,
		},
		{
			name: "bom is skipped with toLine", input: strings.NewReader(bom + plain),
			opts: options{ToLine: null.NewInt(1, true)}, want: []any{header, alice}, readErr: io.EOF,
		},
		{
			name: "bom followed by a quoted field is skipped", input: strings.NewReader(bom + quoted),
			want: []any{[]string{"user,name", "password"}, []string{"1", "2"}}, readErr: io.EOF,
		},
		{
			name: "bom followed by a quoted header is skipped with asObjects", input: strings.NewReader(bom + quoted),
			opts: asObjects, columns: []string{"user,name", "password"},
			want: []any{map[string]string{"user,name": "1", "password": "2"}}, readErr: io.EOF,
		},
		{
			name: "bom followed by a quoted header is skipped with skipFirstLine", input: strings.NewReader(bom + quoted),
			opts: options{SkipFirstLine: true}, want: []any{[]string{"1", "2"}}, readErr: io.EOF,
		},
		{
			name: "bom is skipped with a custom delimiter", input: strings.NewReader(bom + "a;b\n"),
			opts: options{Delimiter: ';'}, want: []any{[]string{"a", "b"}}, readErr: io.EOF,
		},
		{
			name: "bom followed by an empty line is skipped", input: strings.NewReader(bom + "\n" + plain),
			want: []any{header, alice}, readErr: io.EOF,
		},
		{
			name: "only the first bom is skipped", input: strings.NewReader(bom + bom + "a,b\n"),
			want: []any{[]string{bom + "a", "b"}}, readErr: io.EOF,
		},
		{
			name: "input without a bom is unchanged", input: strings.NewReader(plain),
			want: []any{header, alice}, readErr: io.EOF,
		},
		{
			name: "input without a bom is unchanged with asObjects", input: strings.NewReader(plain),
			opts: asObjects, columns: header, want: []any{aliceMap}, readErr: io.EOF,
		},
		{
			name: "a bom in the middle of the input is preserved", input: strings.NewReader("a," + bom + "b\n" + bom + "c,d\n"),
			want: []any{[]string{"a", bom + "b"}, []string{bom + "c", "d"}}, readErr: io.EOF,
		},
		{
			name: "a partial bom prefix is preserved", input: strings.NewReader("\xEF\xBBx,y\n"),
			want: []any{[]string{"\xEF\xBBx", "y"}}, readErr: io.EOF,
		},
		{
			name: "input shorter than a bom is unchanged", input: strings.NewReader("ab"),
			want: []any{[]string{"ab"}}, readErr: io.EOF,
		},
		{name: "empty input returns EOF", input: strings.NewReader(""), readErr: io.EOF},
		{
			name: "empty input fails with asObjects", input: strings.NewReader(""),
			opts: asObjects, newErr: io.EOF,
		},
		{name: "input with only a bom returns EOF", input: strings.NewReader(bom), readErr: io.EOF},
		{
			name: "input with only a bom fails with asObjects", input: strings.NewReader(bom),
			opts: asObjects, newErr: io.EOF,
		},
		{name: "read errors are returned by Read", input: iotest.ErrReader(errSentinel), readErr: errSentinel},
		{
			name: "read errors are returned by NewReaderFrom with asObjects", input: iotest.ErrReader(errSentinel),
			opts: asObjects, newErr: errSentinel,
		},
		{
			name:    "a one-off read error before any data is returned by Read",
			input:   &errOnceReader{err: errSentinel},
			readErr: errSentinel,
		},
		{
			name:    "a one-off read error after less data than a bom is returned by Read",
			input:   &errOnceReader{data: "ab", err: errSentinel},
			readErr: errSentinel,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			r, err := NewReaderFrom(tc.input, tc.opts)
			if tc.newErr != nil {
				require.ErrorIs(t, err, tc.newErr)
				return
			}
			require.NoError(t, err)

			if tc.columns != nil {
				assert.Equal(t, tc.columns, r.columnNames)
			}

			for _, want := range tc.want {
				got, err := r.Read()
				require.NoError(t, err)
				assert.Equal(t, want, got)
			}

			_, err = r.Read()
			require.ErrorIs(t, err, tc.readErr)
		})
	}
}
